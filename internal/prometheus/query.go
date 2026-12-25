package prometheus

import (
	"fmt"
	"strings"
	"unicode/utf8"
)

const MaximumQueryLength = 16 * 1024

func ValidateQuery(subject, value string) error {
	if strings.TrimSpace(value) == "" {
		return fmt.Errorf("%s is required", subject)
	}
	if strings.TrimSpace(value) != value {
		return fmt.Errorf("%s must not have leading or trailing whitespace", subject)
	}
	if utf8.RuneCountInString(value) > MaximumQueryLength {
		return fmt.Errorf("%s must not exceed %d characters", subject, MaximumQueryLength)
	}

	return nil
}
