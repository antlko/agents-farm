package prompt

import (
	"strings"

	"agent-farm/internal/texts"
)

// ServiceVar is one variable a step gets from a service. A secret is named, never shown.
type ServiceVar struct {
	Env    string
	Value  string
	Secret bool
}

// ServiceLine is one service of a step (revision 9). Started is true for a service the
// worker starts for the step (Images and Hosts say what and where); FromWorker is only
// for the preview of a service that belongs to a worker: it shows the name alone.
type ServiceLine struct {
	Name       string
	Kind       string // postgres, mysql, redis, http, ssh, other
	Note       string
	Started    bool
	Images     []string
	Hosts      []string
	Vars       []ServiceVar
	FromWorker bool
}

// kindTitle is the word for a kind of an existing service ("" = none).
func kindTitle(kind string) string {
	switch kind {
	case "postgres":
		return "Postgres"
	case "mysql":
		return "MySQL"
	case "redis":
		return "Redis"
	case "http":
		return "HTTP"
	case "ssh":
		return "SSH"
	}
	return ""
}

// ServiceText writes the lines of the services, one per service. All text of a user
// (names, notes, values) is made one line, so none can start a block of the prompt.
func ServiceText(lines []ServiceLine) string {
	out := make([]string, 0, len(lines))
	for _, l := range lines {
		name := oneLine(l.Name, 64)
		if l.FromWorker {
			out = append(out, "- "+name+" (from the worker)")
			continue
		}
		var what string
		var parts []string
		if l.Started {
			images := make([]string, 0, len(l.Images))
			for _, im := range l.Images {
				images = append(images, oneLine(im, 120))
			}
			what = strings.Join(images, ", ") + ", started for this step, empty"
			if n := oneLine(l.Note, MaxLineChars); n != "" {
				parts = append(parts, n)
			}
			switch len(l.Hosts) {
			case 0:
			case 1:
				parts = append(parts, "host "+oneLine(l.Hosts[0], 64)+".")
			default:
				hosts := make([]string, len(l.Hosts))
				for i, h := range l.Hosts {
					hosts[i] = oneLine(h, 64)
				}
				parts = append(parts, "hosts "+strings.Join(hosts, ", ")+".")
			}
		} else {
			what = "already running"
			if k := kindTitle(l.Kind); k != "" {
				what = k + ", already running"
			}
			if n := oneLine(l.Note, MaxLineChars); n != "" {
				parts = append(parts, n)
			}
		}
		vars := make([]string, 0, len(l.Vars))
		for _, v := range l.Vars {
			if v.Secret {
				vars = append(vars, oneLine(v.Env, 64)+" (secret)")
			} else {
				vars = append(vars, oneLine(v.Env, 64)+"="+oneLine(v.Value, 200))
			}
		}
		if len(vars) > 0 {
			parts = append(parts, strings.Join(vars, ", "))
		}
		line := "- " + name + " (" + what + ")"
		if len(parts) > 0 {
			line += ": " + strings.Join(parts, " ")
		}
		out = append(out, line)
	}
	return strings.Join(out, "\n")
}

// services lists the services of the step after the skills.
func (b *builder) services() {
	if len(b.in.Services) == 0 {
		return
	}
	b.shared(texts.KeyServices, "", "\n\n", texts.ServicesPlaceholder, ServiceText(b.in.Services))
}
