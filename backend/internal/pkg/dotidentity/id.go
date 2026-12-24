// Package dotidentity validates a Dot page identifier, not ownership. The
// format is the compound identifier used by the selected Tincan UI adapter;
// never infer a room or account ID from either segment.
package dotidentity

import "regexp"

var pattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{0,63}~[A-Za-z0-9][A-Za-z0-9_-]{0,63}$`)

func Valid(id string) bool { return pattern.MatchString(id) }
