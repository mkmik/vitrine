//go:build race

package main

func init() { slow = 10 } // the race detector runs code several times slower
