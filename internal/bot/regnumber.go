package bot

import (
	"cmp"
	"strings"
)

// compareRegNumbers orders registration numbers the way a person would: the
// numbers inside them count as numbers, so A-9 comes before A-10. It returns a
// negative number, zero or a positive number, as cmp.Compare does.
func compareRegNumbers(a, b string) int {
	restA, restB := a, b

	for restA != "" && restB != "" {
		numberA, numberB := leadingDigits(restA), leadingDigits(restB)

		if numberA == "" || numberB == "" {
			if c := cmp.Compare(restA[0], restB[0]); c != 0 {
				return c
			}

			restA, restB = restA[1:], restB[1:]

			continue
		}

		// Without leading zeros the longer number is the bigger one, whatever
		// its length: no conversion that could overflow.
		valueA, valueB := strings.TrimLeft(numberA, "0"), strings.TrimLeft(numberB, "0")
		if c := cmp.Or(cmp.Compare(len(valueA), len(valueB)), cmp.Compare(valueA, valueB)); c != 0 {
			return c
		}

		restA, restB = restA[len(numberA):], restB[len(numberB):]
	}

	// Equal so far: the shorter one first, then A-01 and A-1 in a fixed order.
	return cmp.Or(cmp.Compare(len(restA), len(restB)), cmp.Compare(a, b))
}

// leadingDigits returns the digits s starts with.
func leadingDigits(s string) string {
	return s[:len(s)-len(strings.TrimLeft(s, "0123456789"))]
}
