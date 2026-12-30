package domain

import (
	"fmt"
	"regexp"
)

const (
	// MaxTentItems is how many kinds of things one tent may hold.
	MaxTentItems    = 100
	maxItemQuantity = 10_000_000
)

var itemKey = regexp.MustCompile(`^[a-z][a-z0-9_]{0,39}$`)

// Items is what stands in a tent: each kind of thing and how much of it.
type Items map[string]int

// Validate checks what is about to stand in a tent.
func (items Items) Validate() error {
	return itemsProblem(items.problems("items", map[string]string{}))
}

// ValidateCampItems checks what is about to stand in the tents of a camp, by
// tent number.
func ValidateCampItems(tents map[int]Items) error {
	fields := map[string]string{}
	if len(tents) == 0 || len(tents) > MaxImportSize {
		fields["tents"] = fmt.Sprintf("must hold between 1 and %d tents", MaxImportSize)
	}
	for number, items := range tents {
		items.problems(fmt.Sprintf("tents[number=%d].items", number), fields)
	}
	return itemsProblem(fields)
}

func itemsProblem(fields map[string]string) error {
	if len(fields) > 0 {
		return ErrTentItemsInvalid.WithFields(fields)
	}
	return nil
}

func (items Items) problems(at string, fields map[string]string) map[string]string {
	if len(items) > MaxTentItems {
		fields[at] = fmt.Sprintf("at most %d kinds of things per tent", MaxTentItems)
		return fields
	}
	for item, quantity := range items {
		if !itemKey.MatchString(item) {
			fields[at] = "every name must be a lowercase word of at most 40 letters, digits and underscores"
		} else if quantity < 1 || quantity > maxItemQuantity {
			fields[at+"."+item] = fmt.Sprintf("must be between 1 and %d", maxItemQuantity)
		}
	}
	return fields
}
