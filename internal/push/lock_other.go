//go:build !unix

package push

// lock does nothing here: two pushes at once are not prevented. The companion still refuses a
// manifest naming a part it lacks, and the push that gets that answer sends again.
func lock(string, bool) (func(), error) { return func() {}, nil }
