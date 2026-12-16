package shortener

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
)

// Variant is one destination of a split link. Traffic is divided between
// variants in proportion to their weights, for A/B tests and gradual
// rollouts.
type Variant struct {
	// Name identifies the variant in statistics.
	Name   string
	URL    string
	Weight int
}

const (
	MinVariants = 2
	MaxVariants = 10
	MaxWeight   = 1000
)

var variantName = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,31}$`)

// PickVariant chooses a variant in proportion to the weights. The choice
// depends only on roll, so the same roll always lands on the same variant.
// It returns false for a link without variants.
func (l Link) PickVariant(roll uint64) (Variant, bool) {
	total := 0
	for _, v := range l.Variants {
		total += v.Weight
	}
	if total <= 0 {
		return Variant{}, false
	}
	// The bias of reducing a 64-bit roll modulo at most 10,000 is far
	// below anything an experiment could measure.
	n := int(roll % uint64(total))
	for _, v := range l.Variants {
		if n < v.Weight {
			return v, true
		}
		n -= v.Weight
	}
	return l.Variants[len(l.Variants)-1], true
}

// normalizeVariants validates variants and fills in defaults: unnamed
// variants are named a, b, c and so on by position, and a weight of zero
// means 1.
func normalizeVariants(in []Variant, blockedHosts map[string]struct{}) ([]Variant, error) {
	if len(in) < MinVariants || len(in) > MaxVariants {
		return nil, invalid("variants", fmt.Sprintf("must have between %d and %d entries", MinVariants, MaxVariants))
	}

	out := make([]Variant, len(in))
	for i, v := range in {
		field := func(name string) string { return fmt.Sprintf("variants[%d].%s", i, name) }

		if v.Name == "" {
			v.Name = string(rune('a' + i))
		}
		if !variantName.MatchString(v.Name) {
			return nil, invalid(field("name"), "must be 1 to 32 lowercase letters, digits, '-' or '_', starting with a letter or digit")
		}
		if slices.ContainsFunc(out[:i], func(o Variant) bool { return o.Name == v.Name }) {
			return nil, invalid(field("name"), fmt.Sprintf("%q is used more than once", v.Name))
		}

		if v.Weight == 0 {
			v.Weight = 1
		}
		if v.Weight < 1 || v.Weight > MaxWeight {
			return nil, invalid(field("weight"), fmt.Sprintf("must be between 1 and %d", MaxWeight))
		}

		dest, err := normalizeURL(v.URL, blockedHosts)
		if err != nil {
			var ve *ValidationError
			if errors.As(err, &ve) {
				return nil, invalid(field("url"), ve.Message)
			}
			return nil, err
		}
		v.URL = dest
		out[i] = v
	}
	return out, nil
}
