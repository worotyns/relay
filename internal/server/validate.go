package server

import "regexp"

var usernamePattern = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{1,31}$`)
var slugPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{1,39}$`)

func validUsername(s string) bool { return usernamePattern.MatchString(s) }
func validSlug(s string) bool     { return slugPattern.MatchString(s) }
