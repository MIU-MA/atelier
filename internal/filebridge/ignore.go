package filebridge

import (
	"bufio"
	"io"
	"regexp"
	"strings"
)

func IgnoreDefault(name string) bool {
	for _, part := range strings.Split(strings.ToLower(name), "/") {
		switch part {
		case "node_modules", ".venv", "target", "dist", ".git", ".atelier", ".atelier-backup", ".atelier-trash":
			return true
		}
		if strings.HasSuffix(part, ".exe") || strings.HasSuffix(part, ".atelier.part") {
			return true
		}
	}
	return false
}

type rule struct {
	base              string
	match             *regexp.Regexp
	negate, directory bool
}
type Ignore struct{ rules []rule }

func (i *Ignore) Add(base string, r io.Reader) {
	s := bufio.NewScanner(io.LimitReader(r, 64<<10))
	for s.Scan() {
		raw := strings.TrimRight(strings.TrimSuffix(s.Text(), "\r"), " ")
		if raw == "" || raw[0] == '#' {
			continue
		}
		negate := raw[0] == '!'
		if negate {
			raw = raw[1:]
		}
		directory := strings.HasSuffix(raw, "/")
		raw = strings.TrimSuffix(raw, "/")
		anchored := strings.HasPrefix(raw, "/") || strings.Contains(raw, "/")
		raw = strings.TrimPrefix(raw, "/")
		if raw == "" || len(i.rules) >= 1024 {
			continue
		}
		expr := "^"
		if !anchored {
			expr += "(?:.*/)?"
		}
		for j := 0; j < len(raw); j++ {
			switch raw[j] {
			case '*':
				if j+1 < len(raw) && raw[j+1] == '*' {
					j++
					if j+1 < len(raw) && raw[j+1] == '/' {
						j++
						expr += "(?:.*/)?"
					} else {
						expr += ".*"
					}
				} else {
					expr += "[^/]*"
				}
			case '?':
				expr += "[^/]"
			case '\\':
				if j+1 < len(raw) {
					j++
					expr += regexp.QuoteMeta(raw[j : j+1])
				}
			case '[':
				end := strings.IndexByte(raw[j+1:], ']')
				if end > 0 {
					class := raw[j+1 : j+1+end]
					if strings.HasPrefix(class, "!") {
						class = "^" + class[1:]
					}
					expr += "[" + class + "]"
					j += end + 1
				} else {
					expr += "\\["
				}
			default:
				expr += regexp.QuoteMeta(raw[j : j+1])
			}
		}
		if re, err := regexp.Compile(expr + "$"); err == nil {
			i.rules = append(i.rules, rule{base: base, match: re, negate: negate, directory: directory})
		}
	}
}
func (i Ignore) Match(name string, dir bool) bool {
	if IgnoreDefault(name) {
		return true
	}
	excluded := false
	for _, rule := range i.rules {
		relative := name
		if rule.base != "." {
			if !strings.HasPrefix(name, rule.base+"/") {
				continue
			}
			relative = strings.TrimPrefix(name, rule.base+"/")
		}
		if (!rule.directory || dir) && rule.match.MatchString(relative) {
			excluded = !rule.negate
		}
	}
	return excluded
}
