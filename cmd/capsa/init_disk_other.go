//go:build !unix

package main

import "io/fs"

// ownedBy: a system without a file's owner has none to compare.
func ownedBy(fs.FileInfo, int) bool { return true }
