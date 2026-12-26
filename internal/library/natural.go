package library

// NaturalCompare orders slash-separated paths the way audiobook tracks are
// numbered: case-insensitively, with digit runs compared as numbers.
func NaturalCompare(a, b string) int { return naturalCompare(a, b) }
