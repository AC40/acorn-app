package deps

import (
	"reflect"
	"slices"
)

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
