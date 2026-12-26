// Package deps checks that a service gets all that it needs when it is made.
package deps

import (
	"reflect"
	"slices"
)

// Check panics when a field of d, the Deps of a service, is nil. The names in
// optional are the fields that may be. A missing part is a mistake in the
// program, and it must show at the start: an approval gate that is not there
// would let everything through.
func Check(service string, d any, optional ...string) {
	v := reflect.ValueOf(d)
	for i := range v.NumField() {
		name := v.Type().Field(i).Name
		switch f := v.Field(i); f.Kind() {
		case reflect.Pointer, reflect.Interface, reflect.Func, reflect.Map, reflect.Slice:
			if f.IsNil() && !slices.Contains(optional, name) {
				panic(service + ": it cannot work without " + name)
			}
		}
	}
}
