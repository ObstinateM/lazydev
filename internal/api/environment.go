package api

import "fmt"

// Environment is a list of variables, as name=value. It often holds secrets,
// so it travels from a client to the daemon only: never put one in an answer,
// in an event or in a file.
type Environment []string

// String keeps the values out of a log that prints a struct with this field.
func (e Environment) String() string { return fmt.Sprintf("%d hidden variables", len(e)) }
