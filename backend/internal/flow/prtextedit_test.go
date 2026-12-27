package flow_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"agent-farm/internal/api/dto"
	"agent-farm/internal/flow"
	"agent-farm/internal/redact"
	"agent-farm/internal/store"
	"agent-farm/internal/testkit"
)

func addAuthor(t *testing.T, name, email string, k *testkit.Kit) store.CommitAuthor {
	t.Helper()
	a, err := k.St.Q().InsertCommitAuthor(k.Ctx, name, email, k.Clock.Now())
	k.Must(err)
	return a
}

func field(t *testing.T, err error, name string) string {
	t.Helper()
	var fe *flow.Error
	if !errors.As(err, &fe) || fe.Code != dto.ErrInvalid {
		t.Fatalf("want an invalid error, got %v", err)
	}
	return fe.Fields[name]
}

func TestEditedTextAndAuthorReachTheClaim(t *testing.T) {
	k, w, task := toApproval(t)
	a := addAuthor(t, "Ann Example", "ann@example.com", k)
	// the generated text first
	info, err := k.F.PRTextInfoFor(k.Ctx, task.ID)
	k.Must(err)
	if info.Edited || !info.Editable || info.Text.Title == "" || info.AuthorID != nil {
		t.Fatalf("%+v", info)
	}
	k.Must(k.F.SetPRText(k.Ctx, task.ID, &a.ID, &flow.PRTextEdit{Title: " My title ", Body: "My body", CommitMessage: "My commit"}))
	info, err = k.F.PRTextInfoFor(k.Ctx, task.ID)
	k.Must(err)
	if !info.Edited || info.Text.Title != "My title" || info.Text.Body != "My body" || info.Text.CommitMessage != "My commit" || *info.AuthorID != a.ID {
		t.Fatalf("%+v", info)
	}
	// approving saves the task: the edit must survive
	sha := *k.Reload(task.ID).PatchSHA256
	_, err = k.F.Approve(k.Ctx, task.ID, sha)
	k.Must(err)
	if got := k.Reload(task.ID); got.PRTitle != "My title" || got.CommitAuthorID == nil {
		t.Fatalf("a save of the task wiped the edit: %+v", got)
	}
	k.Must(k.F.UndoApprove(k.Ctx, task.ID))
	_, err = k.F.Approve(k.Ctx, task.ID, sha)
	k.Must(err)
	k.Clock.Advance(k.Set.Undo + 1)
	k.Beat(w, nil)
	k.Must(k.F.Sweep(k.Ctx))
	asg := k.MustClaim(w)
	if asg.Push == nil || asg.Push.Message != "My commit" || asg.Push.AuthorName != "Ann Example" || asg.Push.AuthorEmail != "ann@example.com" {
		t.Fatalf("%+v", asg.Push)
	}
	// the step has started: no more edits
	if err := k.F.SetPRText(k.Ctx, task.ID, nil, nil); err == nil {
		t.Fatal("the text must be fixed once the pull request step runs")
	} else if fe := new(flow.Error); !errors.As(err, &fe) || fe.Code != dto.ErrWrongState {
		t.Fatalf("%v", err)
	}
	if info, _ := k.F.PRTextInfoFor(k.Ctx, task.ID); info.Editable {
		t.Fatal("editable while running")
	}
}

func TestFarmAuthorWhenNoneChosenOrDeleted(t *testing.T) {
	k, w, task := toApproval(t)
	a := addAuthor(t, "Ann Example", "ann@example.com", k)
	k.Must(k.F.SetPRText(k.Ctx, task.ID, &a.ID, nil)) // author only: the text stays generated
	if info, _ := k.F.PRTextInfoFor(k.Ctx, task.ID); info.Edited || info.AuthorID == nil {
		t.Fatalf("%+v", info)
	}
	if ok, err := k.St.Q().DeleteCommitAuthor(k.Ctx, a.ID); err != nil || !ok {
		t.Fatal(ok, err)
	}
	if k.Reload(task.ID).CommitAuthorID != nil {
		t.Fatal("the author must be cleared")
	}
	approveAndClaimPR(t, k, w, task) // claims with the farm's own author, no error
}

func TestFarmAuthorIsUsedByDefault(t *testing.T) {
	k, w, task := toApproval(t)
	sha := *k.Reload(task.ID).PatchSHA256
	_, err := k.F.Approve(k.Ctx, task.ID, sha)
	k.Must(err)
	k.Clock.Advance(k.Set.Undo + 1)
	k.Beat(w, nil)
	k.Must(k.F.Sweep(k.Ctx))
	asg := k.MustClaim(w)
	if asg.Push.AuthorName != k.Set.CommitName || asg.Push.AuthorEmail != k.Set.CommitEmail {
		t.Fatalf("%+v", asg.Push)
	}
	if !strings.Contains(asg.Push.Message, "\n\n## Task\n\n") || strings.Contains(asg.Push.Message, "http") {
		t.Fatalf("%q", asg.Push.Message)
	}
}

func TestEditWithSensitiveTextIsRefused(t *testing.T) {
	k, _, task := toApproval(t)
	k.F.KnownFor = func(context.Context, store.Q, store.Task) (redact.Known, error) {
		return redact.Known{Secrets: []string{"s3cr3t-value"}, Logins: []string{"alice"}}, nil
	}
	for _, c := range []struct {
		edit        flow.PRTextEdit
		field, kind string
	}{
		{flow.PRTextEdit{Title: "ok", Body: "mail ann@example.com", CommitMessage: "c"}, "body", "email"},
		{flow.PRTextEdit{Title: "t s3cr3t-value", Body: "b", CommitMessage: "c"}, "title", "secret"},
		{flow.PRTextEdit{Title: "t", Body: "b", CommitMessage: "by alice at 192.0.2.5"}, "commit_message", "address"},
		{flow.PRTextEdit{Title: "t", Body: "DB_PASSWORD=hunter", CommitMessage: "c"}, "body", "password"},
	} {
		err := k.F.SetPRText(k.Ctx, task.ID, nil, &c.edit)
		msg := field(t, err, c.field)
		if !strings.Contains(msg, c.kind) {
			t.Errorf("%s: %q does not name %q", c.field, msg, c.kind)
		}
		for _, leak := range []string{"s3cr3t-value", "ann@example.com", "hunter", "192.0.2.5"} {
			if strings.Contains(msg, leak) {
				t.Errorf("the error repeats a value: %q", msg)
			}
		}
	}
	if k.Reload(task.ID).PRTitle != "" {
		t.Fatal("a refused text must not be stored")
	}
	for _, c := range []flow.PRTextEdit{
		{Title: "", Body: "b", CommitMessage: "c"},
		{Title: "a\nb", Body: "b", CommitMessage: "c"},
		{Title: strings.Repeat("x", 257), Body: "b", CommitMessage: "c"},
		{Title: "t", Body: strings.Repeat("x", flow.PRBodyMax+1), CommitMessage: "c"},
		{Title: "t", Body: "b", CommitMessage: ""},
		{Title: "t", Body: "b\x00", CommitMessage: "c"},
	} {
		if err := k.F.SetPRText(k.Ctx, task.ID, nil, &c); err == nil {
			t.Errorf("accepted %+v", c.Title)
		}
	}
	// an unknown author
	bad := int64(9999)
	if field(t, k.F.SetPRText(k.Ctx, task.ID, &bad, nil), "author_id") == "" {
		t.Error("an unknown author must be a field error")
	}
}

func TestStoredTextIsCleanedAgainAtUse(t *testing.T) {
	k, _, task := toApproval(t)
	k.Must(k.F.SetPRText(k.Ctx, task.ID, nil, &flow.PRTextEdit{Title: "t", Body: "b", CommitMessage: "c"}))
	// a secret created after the text was saved
	k.F.KnownFor = func(context.Context, store.Q, store.Task) (redact.Known, error) {
		return redact.Known{Secrets: []string{"newsecret"}}, nil
	}
	k.Must(k.St.Q().SetPRText(k.Ctx, task.ID, "t newsecret", "b newsecret", "c newsecret"))
	text, err := k.F.PRTextFor(k.Ctx, k.St.Q(), k.Reload(task.ID))
	k.Must(err)
	if strings.Contains(text.Title+text.Body+text.CommitMessage, "newsecret") || len(text.Removed) != 1 || text.Removed[0] != "secret" {
		t.Fatalf("%+v", text)
	}
}

func TestKnownErrorFailsClosed(t *testing.T) {
	k, _, task := toApproval(t)
	k.F.KnownFor = func(context.Context, store.Q, store.Task) (redact.Known, error) {
		return redact.Known{}, errors.New("cannot decrypt")
	}
	if _, err := k.F.PRTextFor(k.Ctx, k.St.Q(), k.Reload(task.ID)); err == nil {
		t.Fatal("a failed lookup must fail the text")
	}
	if err := k.F.SetPRText(k.Ctx, task.ID, nil, &flow.PRTextEdit{Title: "t", Body: "b", CommitMessage: "c"}); err == nil {
		t.Fatal("a failed lookup must fail the save")
	}
}

func TestGeneratedTextHidesWhatIsKnown(t *testing.T) {
	k, _, task := toApproval(t)
	k.F.KnownFor = func(context.Context, store.Q, store.Task) (redact.Known, error) {
		return redact.Known{Secrets: []string{"card limit"}}, nil
	}
	text, err := k.F.PRTextFor(k.Ctx, k.St.Q(), k.Reload(task.ID))
	k.Must(err)
	if strings.Contains(text.Title, "card limit") || !strings.Contains(text.Title, redact.Removed) || len(text.Removed) == 0 {
		t.Fatalf("%+v", text)
	}
	if b := flow.BranchName(store.Task{ID: 3, Title: "Fix token ghp_" + strings.Repeat("a1", 12) + " and mail me@example.com"}); strings.Contains(b, "ghp") || strings.Contains(b, "example") || strings.Contains(b, "removed") {
		t.Fatalf("branch %q", b)
	}
}

func TestResetAndSendBack(t *testing.T) {
	k, _, task := toApproval(t)
	a := addAuthor(t, "Ann Example", "ann@example.com", k)
	edit := &flow.PRTextEdit{Title: "t", Body: "b", CommitMessage: "c"}
	k.Must(k.F.SetPRText(k.Ctx, task.ID, &a.ID, edit))
	k.Must(k.F.ResetPRText(k.Ctx, task.ID))
	got := k.Reload(task.ID)
	if got.PRTitle != "" || got.CommitAuthorID == nil {
		t.Fatalf("reset keeps the author and drops the text: %+v", got)
	}
	k.Must(k.F.SetPRText(k.Ctx, task.ID, &a.ID, edit))
	k.Must(k.F.SendBack(k.Ctx, task.ID, "do it again"))
	got = k.Reload(task.ID)
	if got.PRTitle != "" || got.PRBody != "" || got.CommitMessage != "" || got.CommitAuthorID == nil {
		t.Fatalf("send back clears the text and keeps the author: %+v", got)
	}
}

func TestTextCannotChangeWithoutAPullRequestStepOrAfterCancel(t *testing.T) {
	k, _, task := toApproval(t)
	k.Must(k.F.Cancel(k.Ctx, task.ID))
	if err := k.F.SetPRText(k.Ctx, task.ID, nil, nil); err == nil {
		t.Fatal("a canceled task cannot be edited")
	}
	if err := k.F.ResetPRText(k.Ctx, task.ID); err == nil {
		t.Fatal("a canceled task cannot be reset")
	}
	k2 := testkit.New(t)
	p, r := k2.Project("shop", nil)
	plain := k2.Task(p, r, k2.Spec("name: X\nsteps:\n  - {id: code, type: agent, profile: claude}\n"), nil)
	if _, err := k2.F.PRTextInfoFor(k2.Ctx, plain.ID); err == nil {
		t.Fatal("a task without a pull request step has no text to edit")
	}
}

func TestFailedPullRequestStepCanBeEditedAndRetried(t *testing.T) {
	k, w, task := toApproval(t)
	repo, _ := k.St.Q().RepositoryByID(k.Ctx, task.RepositoryID)
	repo.Provider, repo.URL = "github", "https://github.com/acme/shop"
	k.Must(k.St.Q().UpdateRepository(k.Ctx, repo))
	var seen flow.PRInput
	fail := true
	k.F.OpenPR = func(_ context.Context, in flow.PRInput) (string, error) {
		seen = in
		if fail {
			return "", errors.New("down")
		}
		return "https://github.com/acme/shop/pull/1", nil
	}
	_, pass := approveAndClaimPR(t, k, w, task)
	pass()
	for i := 0; i < 3; i++ {
		k.Must(k.F.ProcessOpenPR(k.Ctx))
	}
	if got := k.Reload(task.ID); got.Status != "failed" {
		t.Fatalf("%s", got.Status)
	}
	k.Must(k.F.SetPRText(k.Ctx, task.ID, nil, &flow.PRTextEdit{Title: "Edited title", Body: "Edited body", CommitMessage: "Edited commit"}))
	fail = false
	k.Must(k.F.Retry(k.Ctx, task.ID))
	a := k.MustClaim(w)
	if a.Push.Message != "Edited commit" {
		t.Fatalf("%q", a.Push.Message)
	}
	k.Pass(w, a)
	k.Must(k.F.ProcessOpenPR(k.Ctx))
	if seen.Title != "Edited title" || seen.Body != "Edited body" {
		t.Fatalf("%+v", seen)
	}
}

// A text that cannot be made (a secret that cannot be read) fails only its own
// pull request step, after the retries, and does not stop the other tasks.
func TestUnreadableSecretFailsOnlyItsOwnPullRequest(t *testing.T) {
	k, w, first := farm(t)
	p, r := k.Project("other", nil)
	second := k.Task(p, r, k.FullSpec(), nil)
	for _, id := range []int64{first.ID, second.ID} {
		repo, _ := k.St.Q().RepositoryByID(k.Ctx, k.Reload(id).RepositoryID)
		repo.Provider, repo.URL = "github", "https://github.com/acme/shop"
		k.Must(k.St.Q().UpdateRepository(k.Ctx, repo))
	}
	for i := 0; i < 6; i++ {
		k.Pass(w, k.MustClaim(w))
	}
	for _, id := range []int64{first.ID, second.ID} {
		if got := k.Reload(id); str(got.HumanReason) != "approval" {
			t.Fatalf("task %d not at approval: %s", id, got.Status)
		}
		_, err := k.F.Approve(k.Ctx, id, *k.Reload(id).PatchSHA256)
		k.Must(err)
	}
	k.Clock.Advance(k.Set.Undo + 1)
	k.Beat(w, nil)
	k.Must(k.F.Sweep(k.Ctx))
	a, b := k.MustClaim(w), k.MustClaim(w)
	k.Pass(w, a)
	k.Pass(w, b)
	k.F.KnownFor = func(_ context.Context, _ store.Q, task store.Task) (redact.Known, error) {
		if task.ID == first.ID {
			return redact.Known{}, errors.New("cannot decrypt SECRET_VALUE_X")
		}
		return redact.Known{}, nil
	}
	var opened []int64
	k.F.OpenPR = func(_ context.Context, in flow.PRInput) (string, error) {
		opened = append(opened, in.Task.ID)
		return "https://git.example.com/pull/1", nil
	}
	for i := 0; i < 3; i++ {
		k.Must(k.F.ProcessOpenPR(k.Ctx))
	}
	if got := k.Reload(second.ID); got.Status != "completed" || len(opened) != 1 || opened[0] != second.ID {
		t.Fatalf("the other task must finish: %s %v", got.Status, opened)
	}
	got := k.Reload(first.ID)
	if got.Status != "failed" || strings.Contains(str(got.FailureMessage), "SECRET_VALUE_X") || str(got.FailureMessage) == "" {
		t.Fatalf("%s %q", got.Status, str(got.FailureMessage))
	}
}
