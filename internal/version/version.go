// Package version holds what build this is. Set at build time from the
// git tag; "dev" otherwise, which the update check treats as newest.
package version

// Version is set by the linker for packaged releases.
var Version = "dev"
