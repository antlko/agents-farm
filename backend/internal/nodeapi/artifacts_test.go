package nodeapi_test

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"agent-farm/internal/config"
	"agent-farm/internal/crypt"
	"agent-farm/internal/nodeapi"
	"agent-farm/internal/protocol"
	"agent-farm/internal/store"
)

var (
	pngBytes  = append([]byte("\x89PNG\r\n\x1a\n"), bytes.Repeat([]byte{1, 2, 3}, 50)...)
	jpegBytes = append([]byte("\xff\xd8\xff\xe0"), bytes.Repeat([]byte{4, 5}, 50)...)
)

func artifactPath(a protocol.Assignment, name string) string {
	return fmt.Sprintf("/api/steps/%d/artifacts/%s?attempt=%d", a.StepID, name, a.Attempt)
}

func TestArtifactUploadRules(t *testing.T) {
	e := setup(t)
	a := claimed(e)
	put := func(name string, body []byte) int {
		resp, _ := e.do("PUT", artifactPath(a, name), body, nil)
		return resp.StatusCode
	}
	if c := put("shot.png", pngBytes); c != 204 {
		t.Fatalf("png: %d", c)
	}
	if c := put("photo.jpeg", jpegBytes); c != 204 {
		t.Fatalf("jpeg: %d", c)
	}
	arts, err := e.k.St.Q().ArtifactsOfTask(e.k.Ctx, a.TaskID)
	e.k.Must(err)
	if len(arts) != 2 || arts[0].ContentType != "image/png" || arts[1].ContentType != "image/jpeg" || arts[0].Size != int64(len(pngBytes)) {
		t.Fatalf("%+v", arts)
	}
	// the disk path comes from ids and the hash, never from the name
	if strings.Contains(arts[0].Path, "shot") || !strings.Contains(arts[0].Path, arts[0].SHA256) {
		t.Fatalf("path %q", arts[0].Path)
	}
	if got := e.k.Files.Size(arts[0].Path); got != int64(len(pngBytes)) {
		t.Fatalf("file size %d", got)
	}

	// a fake .png, and a name that disagrees with the content, are refused
	if c := put("fake.png", []byte("<html>not an image</html>")); c != 400 {
		t.Fatalf("fake png: %d", c)
	}
	if c := put("really-jpeg.png", jpegBytes); c != 400 {
		t.Fatalf("jpeg content with a png name: %d", c)
	}
	// bad names
	for _, n := range []string{"..%2Fx.png", "a%20b.png", "noext", ".png", "a.gif", strings.Repeat("a", 80) + ".png"} {
		if c := put(n, pngBytes); c != 400 && c != 404 {
			t.Errorf("name %q: %d", n, c)
		}
	}
	// the same name replaces the earlier file; the old bytes are removed
	old := arts[0].Path
	newer := append(append([]byte{}, pngBytes...), 9, 9)
	if c := put("shot.png", newer); c != 204 {
		t.Fatalf("replace: %d", c)
	}
	arts, _ = e.k.St.Q().ArtifactsOfTask(e.k.Ctx, a.TaskID)
	if len(arts) != 2 || e.k.Files.Size(old) != 0 {
		t.Fatalf("replace left %d rows, old file size %d", len(arts), e.k.Files.Size(old))
	}
	// oversize
	if c := put("big.png", append(append([]byte{}, pngBytes...), bytes.Repeat([]byte{0}, protocol.MaxArtifactBytes)...)); c != 413 {
		t.Fatalf("oversize: %d", c)
	}
	// at most 10 per attempt
	for i := 3; i <= 10; i++ {
		if c := put(fmt.Sprintf("s%d.png", i), append(append([]byte{}, pngBytes...), byte(i))); c != 204 {
			t.Fatalf("file %d: %d", i, c)
		}
	}
	if c := put("eleven.png", pngBytes); c != 413 {
		t.Fatalf("11th file: %d", c)
	}
	// replacing an existing name is still fine at the limit
	if c := put("s5.png", append(append([]byte{}, pngBytes...), 77)); c != 204 {
		t.Fatalf("replace at the limit: %d", c)
	}
}

func TestArtifactTotalLimit(t *testing.T) {
	e := setup(t)
	a := claimed(e)
	big := func(b byte) []byte {
		return append(append([]byte{}, pngBytes...), bytes.Repeat([]byte{b}, protocol.MaxArtifactBytes-len(pngBytes)-1)...)
	}
	for i := 0; i < 4; i++ {
		if resp, _ := e.do("PUT", artifactPath(a, fmt.Sprintf("b%d.png", i)), big(byte(i)), nil); resp.StatusCode != 204 {
			t.Fatalf("file %d: %d", i, resp.StatusCode)
		}
	}
	if resp, _ := e.do("PUT", artifactPath(a, "b4.png"), big(9), nil); resp.StatusCode != 413 {
		t.Fatalf("over 20 MB together: %d", resp.StatusCode)
	}
}

func TestArtifactHolderAndStepType(t *testing.T) {
	e := setup(t)
	a := claimed(e)
	// another worker does not hold the attempt
	e.k.Worker("other", 2, nil)
	resp, _ := e.do("PUT", artifactPath(a, "x.png"), pngBytes, map[string]string{"Authorization": "Bearer fnk_other"})
	if resp.StatusCode != 409 {
		t.Fatalf("other worker: %d", resp.StatusCode)
	}
	// a stale attempt
	resp, _ = e.do("PUT", fmt.Sprintf("/api/steps/%d/artifacts/x.png?attempt=%d", a.StepID, a.Attempt+1), pngBytes, nil)
	if resp.StatusCode != 409 {
		t.Fatalf("stale attempt: %d", resp.StatusCode)
	}
	// a step that is not an agent step
	e.k.Pass(e.w, a)
	c := e.k.MustClaim(e.w)
	if c.Step.Type != "check" {
		t.Fatal(c.Step.Type)
	}
	resp, _ = e.do("PUT", artifactPath(c, "x.png"), pngBytes, nil)
	if resp.StatusCode != 400 {
		t.Fatalf("check step: %d", resp.StatusCode)
	}
	// after the result the attempt is no longer held
	resp, _ = e.do("PUT", artifactPath(a, "late.png"), pngBytes, nil)
	if resp.StatusCode != 409 {
		t.Fatalf("finished attempt: %d", resp.StatusCode)
	}
	arts, _ := e.k.St.Q().ArtifactsOfTask(e.k.Ctx, a.TaskID)
	if len(arts) != 0 {
		t.Fatalf("nothing should have been stored: %+v", arts)
	}
}

func TestSecretsIncludeSetupSecrets(t *testing.T) {
	e := setup(t)
	p, r := e.k.Project("shop", nil)
	p.SetupSecrets = []string{"NPM_TOKEN", "STRIPE_KEY"}
	e.k.Must(e.k.St.Q().UpdateProject(e.k.Ctx, p))
	for _, n := range []string{"NPM_TOKEN", "STRIPE_KEY", "OTHER"} {
		e.k.Must(e.k.St.Q().UpsertSecret(e.k.Ctx, p.ID, n, e.k.Box.Seal("v-"+n, crypt.SecretAAD(p.ID, n)), e.k.Clock.Now()))
	}
	spec := e.k.Spec("name: S\nsteps:\n  - {id: code, type: agent, profile: claude, secrets: [STRIPE_KEY]}\n  - {id: review, type: reviewer, profile: claude, secrets: [OTHER]}\n  - {id: approve, type: approval}\n  - {id: pr, type: pull_request}\n")
	e.k.Task(p, r, spec, nil)
	a := e.k.MustClaim(e.w)
	if got := strings.Join(a.Secrets, ","); got != "STRIPE_KEY,NPM_TOKEN" {
		t.Fatalf("assignment secrets %s", got)
	}
	_, body := e.do("POST", stepPath(a, "/secrets", ""), nil, nil)
	var sr protocol.SecretsResponse
	e.k.Must(unmarshal(body, &sr))
	if len(sr.Secrets) != 2 || sr.Secrets["NPM_TOKEN"] != "v-NPM_TOKEN" || sr.Secrets["STRIPE_KEY"] != "v-STRIPE_KEY" {
		t.Fatalf("secrets %v", sr.Secrets)
	}
	if n := logRows(e); n != 2 {
		t.Fatalf("both are audited: %d", n)
	}
	// a reviewer step reads its own secrets only, and runs no setup script
	e.k.Pass(e.w, a)
	rv := e.k.MustClaim(e.w)
	if got := strings.Join(rv.Secrets, ","); got != "OTHER" || rv.SetupCommand != "" {
		t.Fatalf("reviewer secrets %q setup %q", got, rv.SetupCommand)
	}
}

// Amendment 1: a repository linked only to a git account is cloned and pushed
// with the account's credential, which the secrets call hands out through the
// Creds function (api.New wires the real one).
func TestSecretsHandOutTheAccountCredential(t *testing.T) {
	e := setup(t)
	p, r := e.k.Project("shop", nil)
	acc, err := e.k.St.CreateGitAccount(e.k.Ctx, store.GitAccount{Provider: "github", BaseURL: "https://github.com", Name: "me", Username: "me"}, "ghp_account",
		func(id int64, tok string) []byte { return []byte(tok) }, e.k.Clock.Now())
	e.k.Must(err)
	r.GitAccountID = &acc.ID
	e.k.Must(e.k.St.Q().UpdateRepository(e.k.Ctx, r))
	api := &nodeapi.API{F: e.k.F, D: e.k.D, St: e.k.St, Files: e.k.Files, Box: e.k.Box, Hub: e.k.Hub,
		Cfg: config.Config{PublicURL: "http://farm.test", Lease: e.k.Set.Lease},
		Creds: func(_ context.Context, repo store.Repository) (string, string, bool, error) {
			if repo.GitAccountID == nil {
				return "", "", false, nil
			}
			return "x-access-token", "ghp_account", true, nil
		}}
	mux := http.NewServeMux()
	api.Mount(mux)
	srv := httptest.NewServer(mux)
	defer srv.Close()
	e.srv = srv

	e.k.Task(p, r, e.k.DefaultSpec(), nil)
	a := e.k.MustClaim(e.w)
	if !a.Repo.NeedsCredential {
		t.Fatal("the worker must ask for the credential")
	}
	_, body := e.do("POST", stepPath(a, "/secrets", ""), nil, nil)
	var sr protocol.SecretsResponse
	e.k.Must(unmarshal(body, &sr))
	if sr.Git == nil || sr.Git.Password != "ghp_account" || sr.Git.Username != "x-access-token" {
		t.Fatalf("%s", body)
	}
}

// A reviewer or planner takes screenshots unless it says browser: false.
func TestAReviewerWithABrowserMayUploadScreenshots(t *testing.T) {
	e := setup(t)
	w := e.k.Worker("browser", 4, func(i *store.WorkerInfo) { i.Capabilities = append(i.Capabilities, protocol.CapBrowser) })
	auth := map[string]string{"Authorization": "Bearer fnk_browser"}
	for _, tc := range []struct {
		needs string
		want  int
	}{{"", 204}, {", needs: [browser]", 204}, {", browser: false", 400}} {
		p, r := e.k.Project("shop"+strings.ReplaceAll(tc.needs, " ", ""), nil)
		e.k.Task(p, r, e.k.Spec("name: R\nsteps:\n  - {id: code, type: agent, profile: claude}\n  - {id: review, type: reviewer, profile: claude"+tc.needs+"}\n  - {id: approve, type: approval}\n"), nil)
		code := e.k.MustClaim(w)
		e.k.Pass(w, code)
		rv := e.k.MustClaim(w)
		if rv.Step.Type != "reviewer" {
			t.Fatal(rv.Step.Type)
		}
		resp, body := e.do("PUT", artifactPath(rv, "look.png"), pngBytes, auth)
		if resp.StatusCode != tc.want {
			t.Fatalf("reviewer with %q: %d %s", tc.needs, resp.StatusCode, body)
		}
	}
}
