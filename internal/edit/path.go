package edit

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
)

// Path is the way to a value, from the top of the file.
type Path []Step

// Step goes into an object by a name, or into a list by an index.
type Step struct {
	Name  string
	Index int
	// InList is true when Index counts and not Name.
	InList bool
}

// ParsePath reads a path such as services.billing.url or servers[0].url. A
// backslash makes a normal character of the dot, the bracket or the backslash
// after it. This is the syntax of `helm --set`.
func ParsePath(text string) (Path, error) {
	var steps Path
	for at := 0; ; {
		var name strings.Builder
		start := at
		for ; at < len(text) && text[at] != '.' && text[at] != '['; at++ {
			if text[at] == '\\' {
				if at++; at == len(text) || !strings.ContainsRune(`.[]\`, rune(text[at])) {
					return nil, errors.New(`has a \ that is not before a dot, a bracket or another \`)
				}
			}
			name.WriteByte(text[at])
		}
		// Only a list at the top of the file begins with an index.
		if at > start {
			steps = append(steps, Step{Name: name.String()})
		} else if start > 0 || at == len(text) || text[at] != '[' {
			return nil, errors.New("has an empty part")
		}
		for at < len(text) && text[at] == '[' {
			end := strings.IndexByte(text[at:], ']')
			index, err := strconv.Atoi(text[at+1 : at+max(end, 1)])
			if end < 0 || err != nil || index < 0 {
				return nil, errors.New(`needs a number between [ and ], such as servers[0]. Write \[ for a name that has a bracket`)
			}
			steps = append(steps, Step{Index: index, InList: true})
			at += end + 1
		}
		switch {
		case at == len(text):
			return steps, nil
		case text[at] != '.':
			return nil, errors.New("needs a dot after ]")
		}
		at++
	}
}

// Name is the path of a key that has no inside, as in a .env file.
func Name(name string) Path { return Path{{Name: name}} }

func (p Path) String() string {
	var text strings.Builder
	for i, step := range p {
		if step.InList {
			fmt.Fprintf(&text, "[%d]", step.Index)
			continue
		}
		if i > 0 {
			text.WriteByte('.')
		}
		text.WriteString(strings.NewReplacer(`\`, `\\`, ".", `\.`, "[", `\[`).Replace(step.Name))
	}
	return text.String()
}

// Within tells whether a path is another one, or leads inside of it.
func (p Path) Within(other Path) bool {
	if len(p) < len(other) {
		return false
	}
	for i, step := range other {
		if p[i] != step {
			return false
		}
	}
	return true
}
