// Package secret hides values that nobody should see by accident.
package secret

import (
	"cmp"
	"net/url"
	"regexp"
	"slices"
	"strings"
)

// Mask takes the place of a value. It always has the same length, because the
// one of a password helps to guess it.
const Mask = "********"

// shortest is the length of the shortest value that is looked for in a text
// that somebody else wrote. A shorter one is there by chance too often.
const shortest = 8

// password finds the one of an address such as postgres://app:password@host.
var password = regexp.MustCompile(`(://[^/?#\s:@]*:)[^/?#\s]*@`)

// Address hides the password of an address, if it has one.
func Address(address string) string { return password.ReplaceAllString(address, "${1}"+Mask+"@") }

// Source is Address for a text with references, such as
// postgres://app:${env.DB_PASSWORD}@host. These say where a password is, and not
// what it is, so they stay.
func Source(text string) string {
	return password.ReplaceAllStringFunc(text, func(address string) string {
		if strings.Contains(address, "${") {
			return address
		}
		return Address(address)
	})
}

// Values are secrets to find in the texts of other programs. They never belong
// in a log or in an answer, so a print of them shows nothing.
type Values struct{ all []string }

// NewValues takes each line of a value for a secret of its own: a program prints
// a private key line by line. It also takes the form that a value has inside an
// address.
func NewValues(values []string) Values {
	var all []string
	for _, value := range values {
		for line := range strings.Lines(value) {
			line = strings.TrimSpace(line)
			for _, form := range []string{line, url.QueryEscape(line), url.PathEscape(line)} {
				if len(form) >= shortest && len(line) >= shortest && !slices.Contains(all, form) {
					all = append(all, form)
				}
			}
		}
	}
	return sorted(all)
}

// sorted puts the longest first, because one may be a part of another.
func sorted(all []string) Values {
	slices.SortStableFunc(all, func(a, b string) int { return cmp.Compare(len(b), len(a)) })
	return Values{all}
}

// And returns the secrets of two lists together.
func (v Values) And(others Values) Values {
	all := slices.Clone(v.all)
	for _, other := range others.all {
		if !slices.Contains(all, other) {
			all = append(all, other)
		}
	}
	return sorted(all)
}

// Hide returns a text without the secrets that it repeats.
func (v Values) Hide(text string) string {
	for _, value := range v.all {
		text = strings.ReplaceAll(text, value, Mask)
	}
	return text
}

func (v Values) String() string { return Mask }
