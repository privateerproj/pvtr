// The end to end test copies this file over the generated plugin's
// data/data_collection.go. It keeps the template's Payload, and its loader
// fails when the target's "loader" var is "fail".
package data

import (
	"errors"

	"github.com/privateerproj/privateer-sdk/config"
)

// Payload is the template's payload: the run's config.
type Payload struct {
	Config *config.Config
}

// Loader returns the payload, or an error when the loader var asks for one.
func Loader(cfg *config.Config) (payload any, err error) {
	if cfg.GetString("loader") == "fail" {
		return nil, errors.New("fixture loader failed")
	}
	return Payload{Config: cfg}, nil
}
