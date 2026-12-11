package model

import (
	"errors"
	"fmt"

	"github.com/QuantumNous/new-api/common"
)

// validateChannelOtherSettings performs the small amount of structural
// validation needed before persisting channel "other settings".  The
// reasoning_effort block is intentionally validated here (rather than in a
// controller) so every write path gets the same behaviour.
func validateChannelOtherSettings(raw string) error {
	if raw == "" {
		return nil
	}
	var settings map[string]any
	if err := common.UnmarshalJsonStr(raw, &settings); err != nil {
		return err
	}
	value, ok := settings["reasoning_effort"]
	if !ok || value == nil {
		return nil
	}
	block, ok := value.(map[string]any)
	if !ok {
		return errors.New("reasoning_effort must be an object")
	}
	supported, exists := block["supported"]
	if !exists || supported == nil {
		return errors.New("reasoning_effort supported must contain at least one known reasoning effort")
	}
	items, ok := supported.([]any)
	if !ok {
		return errors.New("reasoning_effort supported must be an array")
	}
	known := map[string]struct{}{"none": {}, "low": {}, "medium": {}, "high": {}, "xhigh": {}, "max": {}}
	count := 0
	for _, item := range items {
		name, ok := item.(string)
		if ok {
			if _, found := known[name]; found {
				count++
			}
		}
	}
	if count == 0 {
		return fmt.Errorf("reasoning_effort must contain at least one known reasoning effort")
	}
	return nil
}
