//go:build !linux

package fsx

func caseInsensitive(string) bool { return false }
