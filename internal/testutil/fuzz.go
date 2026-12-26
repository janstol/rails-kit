package testutil

import (
	"fmt"
	"os"
	"reflect"
	"testing"
)

// FuzzSeed reads a text fixture before fuzzing starts.
func FuzzSeed(f *testing.F, path string) string {
	f.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		f.Fatal(err)
	}
	return string(data)
}

// Repeat compares two independent parses, including partial results and diagnostics on failure.
func Repeat[T any](t *testing.T, parse func() (T, error)) (T, T) {
	t.Helper()
	a, errA := parse()
	b, errB := parse()
	if fmt.Sprintf("%T: %v", errA, errA) != fmt.Sprintf("%T: %v", errB, errB) {
		t.Fatalf("inconsistent errors: %v and %v", errA, errB)
	}
	if !reflect.DeepEqual(a, b) {
		t.Fatalf("inconsistent results: %#v and %#v", a, b)
	}
	return a, b
}
