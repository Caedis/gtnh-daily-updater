package profile

import (
	"fmt"
	"reflect"
	"strings"

	"github.com/spf13/pflag"
)

// Settings returns the names of all profile settings. A setting has the same
// name in the file and as a flag.
func Settings() []string {
	var names []string
	(&Profile{}).each(func(name string, _ reflect.Value) { names = append(names, name) })
	return names
}

// Apply sets the flags that were not given on the command line to the profile's
// values. Settings without a flag in fs are skipped.
func (p *Profile) Apply(fs *pflag.FlagSet) error {
	var err error
	p.each(func(name string, field reflect.Value) {
		flag := fs.Lookup(name)
		if err != nil || field.IsNil() || flag == nil || flag.Changed {
			return
		}
		if setErr := flag.Value.Set(fmt.Sprint(field.Elem().Interface())); setErr != nil {
			err = fmt.Errorf("%s: %w", name, setErr)
		}
	})
	return err
}

// FromFlags returns a profile of the flags given on the command line.
func FromFlags(fs *pflag.FlagSet) *Profile {
	p := &Profile{}
	p.each(func(name string, field reflect.Value) {
		if !fs.Changed(name) {
			return
		}
		var value any
		switch field.Type().Elem().Kind() {
		case reflect.Bool:
			v, _ := fs.GetBool(name)
			value = &v
		case reflect.Int:
			v, _ := fs.GetInt(name)
			value = &v
		default:
			v, _ := fs.GetString(name)
			value = &v
		}
		field.Set(reflect.ValueOf(value))
	})
	return p
}

// each calls fn with the name and pointer field of every setting.
func (p *Profile) each(fn func(name string, field reflect.Value)) {
	v := reflect.ValueOf(p).Elem()
	for i := range v.NumField() {
		name, _, _ := strings.Cut(v.Type().Field(i).Tag.Get("toml"), ",")
		fn(name, v.Field(i))
	}
}
