package config

import (
	"encoding/json"
	"errors"

	"gopkg.in/yaml.v3"
)

type Share string

// Shares reports whether the assistant is given, without a step of the user's, what a step was not approved to
// give it: a file it asks to read, and the output of a command run from a block. "mode" leaves that to the
// execution mode, which shares in auto mode and asks in the others; "on" and "off" are the user's own word and
// hold in every mode.
func (e Execution) Shares() bool {
	switch e.AutoShare {
	case "on":
		return true
	case "off":
		return false
	}
	return e.Mode == "auto"
}

// SharesShells reports whether what stands in the user's shells goes to the assistant with each request. a
// shell is the user's own, so only their word shares it; no mode does.
func (e Execution) SharesShells() bool {
	return e.AutoShare == "on"
}

// UnmarshalJSON reads mode, on or off, and the true or false an older build wrote.
func (s *Share) UnmarshalJSON(data []byte) error {
	var value any
	if err := json.Unmarshal(data, &value); err != nil {
		return err
	}
	return s.take(value)
}

// UnmarshalYAML reads mode, on or off, and the true or false an older build wrote.
func (s *Share) UnmarshalYAML(node *yaml.Node) error {
	var value any
	if err := node.Decode(&value); err != nil {
		return err
	}
	return s.take(value)
}

// take sets the value from a decoded setting; yaml reads a bare on or off as true or false.
func (s *Share) take(value any) error {
	switch value := value.(type) {
	case bool:
		if *s = "off"; value {
			*s = "on"
		}
	case string:
		*s = Share(value)
	default:
		return errors.New("execution.auto_share must be mode, on or off")
	}
	return nil
}
