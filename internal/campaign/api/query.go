package api

import (
	"net/url"
	"strconv"

	"github.com/google/uuid"
)

// pageLimit reads the limit parameter: absent or empty means def, anything that
// is not a whole number from 1 to upper is a field error. The API is strict on
// purpose: a limit that is silently clamped hides a client bug. An empty value
// is "not given", as in the documented URL shapes (?channel=&state=).
func pageLimit(q url.Values, name string, def, upper int, fe *fieldErrors) int {
	if q.Get(name) == "" {
		return def
	}
	n, err := strconv.Atoi(q.Get(name))
	switch {
	case err != nil:
		fe.add(name, fieldInvalid, "%s must be a whole number", name)
		return def
	case n < 1 || n > upper:
		fe.add(name, fieldOutOfRange, "%s must be between 1 and %d, got %d", name, upper, n)
		return def
	}
	return n
}

// pageCursor reads the before parameter, the id the previous page ended at.
func pageCursor(q url.Values, fe *fieldErrors) *uuid.UUID {
	raw := q.Get("before")
	if raw == "" {
		return nil
	}
	id, ok := parseID(raw)
	if !ok {
		fe.add("before", fieldInvalid, "before must be the next value of the previous page")
		return nil
	}
	return &id
}
