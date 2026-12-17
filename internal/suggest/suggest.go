// Package suggest finds the name that a person probably meant.
package suggest

import "strings"

// Nearest returns the known name that is closest to a mistyped one, or "" when
// none is close enough to be worth telling.
func Nearest(name string, known []string) string {
	found, best := "", 0
	typed := plain(name)
	for _, candidate := range known {
		other := plain(candidate)
		distance := distance(typed, other)
		// One mistake in a short name, and about one for three letters in a longer
		// one. A beginning such as "depends" is enough too.
		close := distance <= max(1, min(len(typed), len(other))/3) && distance < len(other)
		if begins := len(typed) >= 3 && strings.HasPrefix(other, typed); !close && !begins {
			continue
		}
		if candidate != name && (found == "" || distance < best) {
			found, best = candidate, distance
		}
	}
	return found
}

// plain leaves out what people write in several ways, as in dependsOn and
// depends_on.
func plain(name string) string {
	return strings.NewReplacer("-", "", "_", "", ".", "").Replace(strings.ToLower(name))
}

// distance counts the letters to add, remove, replace or swap with the next one
// to go from one name to the other.
func distance(a, b string) int {
	from, to := []rune(a), []rune(b)
	rows := [3][]int{make([]int, len(to)+1), make([]int, len(to)+1), make([]int, len(to)+1)}
	for j := range rows[1] {
		rows[1][j] = j
	}
	for i := 1; i <= len(from); i++ {
		before, last, row := rows[0], rows[1], rows[2]
		row[0] = i
		for j := 1; j <= len(to); j++ {
			same := 1
			if from[i-1] == to[j-1] {
				same = 0
			}
			row[j] = min(last[j]+1, row[j-1]+1, last[j-1]+same)
			if i > 1 && j > 1 && from[i-1] == to[j-2] && from[i-2] == to[j-1] {
				row[j] = min(row[j], before[j-2]+1)
			}
		}
		rows = [3][]int{last, row, before}
	}
	return rows[1][len(to)]
}
