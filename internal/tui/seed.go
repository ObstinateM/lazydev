package tui

import (
	"strings"

	"github.com/ObstinateM/lazydev/internal/api"
)

// seedFailed tells whether a database is down because of its seed. After a seed
// by hand that failed, the database goes on, and may fail later for another
// reason.
func seedFailed(service api.Service) bool {
	return service.State == api.StateFailed && service.Seed != nil && service.Seed.Error != "" &&
		strings.HasPrefix(service.Error, service.Seed.Error)
}

// seed says whether the data of a database was seeded, for the Info tab.
func (t theme) seed(service api.Service) span {
	switch seed := service.Seed; {
	case service.State == api.StateSeeding:
		return span{"runs now", t.busy}
	case seedFailed(service):
		return span{"failed, it runs again at the next start", t.bad}
	case seed.Error != "":
		return span{"the last one failed: " + seed.Error, t.bad}
	case seed.Skipped != "":
		when := ""
		if len(service.UsedBy) > 1 {
			when = ", once no other workspace uses it"
		}
		return span{"did not run: " + seed.Skipped + ". To run it on this data" + when + ": lazydev db seed " + service.Name, t.busy}
	case seed.Done != nil && *seed.Done:
		return span{"done", t.plain}
	}
	return span{"runs at the first start of a new database", t.plain}
}
