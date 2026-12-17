package workspace

import (
	"fmt"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"go.yaml.in/yaml/v4"

	"github.com/ObstinateM/lazydev/internal/secret"
)

// The modes that every service has. The other ones are the names of its
// remotes.
const (
	// Local runs the service on this machine.
	Local = "local"
	// Off runs nothing, and the service has no address.
	Off = "off"
)

// Remote is a deployed instance of a service.
type Remote struct {
	Name string
	// Pos is the place of the name.
	Pos     Pos
	Address Address
}

// Address is how the other services reach a service. Every part is "" when the
// service has no address.
type Address struct {
	// URL never ends with a slash, so that ${billing.url}/invoices works in
	// every mode.
	URL string
	// Host has no port, and no brackets around an IPv6 address.
	Host string
	// Port is the usual one of the scheme when the URL has none, or "" when the
	// scheme is not one of the web.
	Port string
}

// AddressFields are the parts of an address that a reference can ask for.
var AddressFields = []string{"url", "host", "port"}

// Field returns a part by the name that references use.
func (a Address) Field(name string) string {
	switch name {
	case "url":
		return a.URL
	case "host":
		return a.Host
	case "port":
		return a.Port
	}
	return ""
}

// At returns the same address for who calls this machine by another name.
func (a Address) At(host string) Address {
	if a.Host == "" {
		return a
	}
	return Address{URL: strings.Replace(a.URL, a.Host, host, 1), Host: host, Port: a.Port}
}

// DefaultMode is the mode of a service when nobody chose another one.
func (s *Service) DefaultMode() string {
	if s.Mode.IsSet() {
		return s.Mode.Value
	}
	return Local
}

// Modes returns every mode of the service, the remotes in the order of the
// file.
func (s *Service) Modes() []string {
	modes := []string{Local}
	for _, remote := range s.Remotes {
		modes = append(modes, remote.Name)
	}
	return append(modes, Off)
}

// Address returns the address of the service in a mode. A local service
// without a port has none.
func (s *Service) Address(mode string) Address {
	if mode == Local && s.Port.IsSet() {
		port := strconv.Itoa(s.Port.Value)
		return Address{URL: "http://localhost:" + port, Host: "localhost", Port: port}
	}
	for _, remote := range s.Remotes {
		if remote.Name == mode {
			return remote.Address
		}
	}
	return Address{}
}

func decodeRemotes(d *decoder, s *Service, value *yaml.Node) {
	for _, e := range d.entries(value, s.what("remotes")) {
		name := e.key.Value
		switch {
		case name == Local || name == Off:
			d.fail(e.key, "%q is a mode that every service has, so a remote of service %q needs another name", name, s.Name)
		case !serviceName.MatchString(name):
			d.fail(e.key, "the remote name %q may only use letters, digits, dashes and underscores", name)
		default:
			address := d.remote(e.value, fmt.Sprintf("remote %q of service %q", name, s.Name))
			s.Remotes = append(s.Remotes, Remote{Name: name, Pos: d.pos(e.key), Address: address})
		}
	}
}

func (d *decoder) remote(node *yaml.Node, what string) Address {
	field := d.text(node, what)
	if !field.IsSet() {
		return Address{}
	}
	u, err := url.Parse(field.Value)
	if err != nil || u.Scheme == "" || u.Hostname() == "" || !validPort(u.Port()) {
		d.fail(node, "%s must be a full address, such as https://billing.example.com, not %q", what, secret.Address(field.Value))
		return Address{}
	}
	port := u.Port()
	if port == "" {
		port = map[string]string{"http": "80", "ws": "80", "https": "443", "wss": "443"}[u.Scheme]
	}
	return Address{URL: strings.TrimRight(field.Value, "/"), Host: u.Hostname(), Port: port}
}

func validPort(port string) bool {
	if port == "" {
		return true
	}
	number, err := strconv.Atoi(port)
	return err == nil && number >= 1 && number <= 65535
}

// mode checks what depends on several keys of a service.
func (d *decoder) mode(s *Service) {
	if s.IsTask() && len(s.Remotes) > 0 {
		d.add(s.Remotes[0].Pos, "service %q is a task, which has no address, so it cannot have remotes", s.Name)
	}
	if s.AllowRemote.IsSet() && !s.IsTask() {
		d.add(s.AllowRemote.Pos, "%s only goes with type: task", s.what("allow_remote"))
	}
	if s.Mode.IsSet() && !slices.Contains(s.Modes(), s.Mode.Value) {
		d.add(s.Mode.Pos, "%s must be one of: %s, not %q", s.what("mode"), strings.Join(s.Modes(), ", "), s.Mode.Value)
		d.near(s.Mode.Value, s.Modes())
	}
}
