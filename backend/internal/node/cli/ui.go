package cli

import (
	"bufio"
	"fmt"
	"io"
	"strings"
)

// prompter asks questions on the terminal. install.sh runs the script through
// a pipe, so questions go to /dev/tty, never to stdin.
type prompter struct {
	a   *app
	tty io.ReadWriteCloser
	r   *bufio.Reader
	yes bool // --yes: take every default, ask nothing
}

func (a *app) newPrompter(yes bool) *prompter { return &prompter{a: a, yes: yes} }

// Interactive reports whether questions can be asked.
func (p *prompter) Interactive() bool {
	if p.yes {
		return false
	}
	return p.open() == nil
}

func (p *prompter) open() error {
	if p.tty != nil {
		return nil
	}
	if p.a.env.OpenTTY == nil {
		return fmt.Errorf("no terminal")
	}
	t, err := p.a.env.OpenTTY()
	if err != nil {
		return err
	}
	p.tty, p.r = t, bufio.NewReader(t)
	return nil
}

func (p *prompter) Close() {
	if p.tty != nil {
		p.tty.Close()
	}
}

// errNoTTY explains how to run without questions.
func errNoTTY(what, flags string) *userError {
	return fail(ExitUsage, "Cannot ask "+what+": there is no terminal here.",
		"Run it again with --yes and the options that answer the questions, for example:\n  "+flags)
}

// Ask asks for a line with a default. It needs a terminal.
func (p *prompter) Ask(question, def string) (string, error) {
	if err := p.open(); err != nil {
		return "", err
	}
	if def != "" {
		fmt.Fprintf(p.tty, "%s [%s]: ", question, def)
	} else {
		fmt.Fprintf(p.tty, "%s: ", question)
	}
	line, err := p.r.ReadString('\n')
	if err != nil && line == "" {
		return "", err
	}
	line = strings.TrimSpace(line)
	if line == "" {
		return def, nil
	}
	return line, nil
}

// Confirm asks a yes/no question. With --yes it returns the default.
func (p *prompter) Confirm(question string, defYes bool) (bool, error) {
	if p.yes {
		return defYes, nil
	}
	d := "y/N"
	if defYes {
		d = "Y/n"
	}
	ans, err := p.Ask(question+" ("+d+")", "")
	if err != nil {
		return false, err
	}
	switch strings.ToLower(ans) {
	case "":
		return defYes, nil
	case "y", "yes":
		return true, nil
	}
	return false, nil
}

// Say prints text on the terminal (so it shows even when stdout is piped).
func (p *prompter) Say(format string, args ...any) {
	if p.open() == nil {
		fmt.Fprintf(p.tty, format, args...)
	}
}

// Secret reads hidden input from the terminal: a paste over several lines
// is joined and all whitespace removed.
func (p *prompter) Secret(question string) (string, error) {
	if err := p.open(); err != nil {
		return "", err
	}
	fmt.Fprintf(p.tty, "%s (input is hidden): ", question)
	var s string
	var err error
	if p.a.env.ReadSecret != nil {
		s, err = p.a.env.ReadSecret(p.tty)
	} else {
		s, err = readHidden(p.tty)
	}
	fmt.Fprintln(p.tty)
	return cleanSecret(s), err
}
