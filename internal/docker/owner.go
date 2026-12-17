package docker

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strings"
)

// The labels that prove where a container or a volume comes from.
const (
	labelHome    = "lazydev.home"
	labelService = "lazydev.service"
	// labelName and labelPath are for the person who looks at them.
	labelName = "lazydev.name"
	labelPath = "lazydev.path"
	// labelID tells two volumes with the same name apart, see Volume.
	labelID = "lazydev.id"
)

// Owner is the service that containers and volumes belong to.
type Owner struct {
	// Home is the folder of the daemon. Two daemons may run the same service,
	// and each one has its own container and its own data.
	Home string `json:"home"`
	// Service is the id of the service.
	Service string `json:"service"`
	// Name is the one that a person knows, such as shop/orders-db.
	Name string `json:"name"`
}

// Container returns the name of the container of the owner.
func (o Owner) Container() string { return "lazydev-" + short(o.Home) + "-" + o.Service }

// Volumes returns the volumes that keep some folders of the container. The
// name follows from the folder, so a change in the order of the folders, or a
// new one, never gives the data of one folder to another.
func (o Owner) Volumes(paths []string) []Volume {
	volumes := make([]Volume, len(paths))
	for i, path := range paths {
		volumes[i] = Volume{Name: o.Container() + "-" + short(path), Path: path}
	}
	return volumes
}

func short(text string) string {
	sum := sha256.Sum256([]byte(text))
	return hex.EncodeToString(sum[:4])
}

func (o Owner) labels() []string {
	return []string{
		"--label", labelHome + "=" + o.Home, "--label", labelService + "=" + o.Service, "--label", labelName + "=" + o.Name,
	}
}

// columns makes docker print the two labels of the owner after other columns,
// and owns reads them back.
const columns = `{{"\t"}}{{.Label "` + labelHome + `"}}{{"\t"}}{{.Label "` + labelService + `"}}`

func (o Owner) owns(fields []string) bool {
	last := len(fields) - 2
	return last >= 0 && fields[last] == o.Home && fields[last+1] == o.Service
}

// rows splits what docker prints with such columns.
func rows(output string) [][]string {
	var all [][]string
	for line := range strings.Lines(output) {
		all = append(all, strings.Split(strings.TrimRight(line, "\r\n"), "\t"))
	}
	return all
}

func notOurs(kind, name string) error {
	return fmt.Errorf("the %s %s exists and LazyDev did not create it, so it was left alone. Rename it or remove it yourself", kind, name)
}
