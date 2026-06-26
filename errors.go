package ssr

import (
	"errors"
	"fmt"

	v8 "rogchap.com/v8go"
)

func wrapJSErr(err error, where string) error {
	var jsErr *v8.JSError
	if errors.As(err, &jsErr) {
		return fmt.Errorf("%s: %s\n%s", where, jsErr.Message, jsErr.StackTrace)
	}
	return fmt.Errorf("%s: %w", where, err)
}
