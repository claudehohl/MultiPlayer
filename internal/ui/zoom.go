//go:build !android

package ui

// zoom scales every size the interface sets itself. The layout is drawn for
// the kitchen panel (800x480, read from a step away), where it is 1.
const zoom = 1
