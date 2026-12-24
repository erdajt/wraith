package plugin

import (
	"reflect"
	"testing"
)

// TestManifestCloneKeepsEveryFieldAndSharesNone fills every field there is, so one added later is covered too.
func TestManifestCloneKeepsEveryFieldAndSharesNone(t *testing.T) {
	var original Manifest
	fillValue(reflect.ValueOf(&original).Elem())
	copy := cloneManifest(original)
	if !reflect.DeepEqual(copy, original) {
		t.Fatalf("the copy differs:\n%+v\n%+v", copy, original)
	}
	reportShared(t, "manifest", reflect.ValueOf(original), reflect.ValueOf(copy))

	sparse := Manifest{Resources: []string{}}
	if copy := cloneManifest(sparse); !reflect.DeepEqual(copy, sparse) {
		t.Fatalf("a nil or empty value changed: %+v", copy)
	}
}

// fillValue gives every field a value and every slice, map and pointer one element, apart from the tool catalog.
// an any gets plain text, because values nested in a provider's extra options are shared on purpose.
func fillValue(v reflect.Value) {
	switch v.Kind() {
	case reflect.Struct:
		for i := range v.NumField() {
			if v.Type().Field(i).Name != "ToolCatalog" {
				fillValue(v.Field(i))
			}
		}
	case reflect.Slice:
		v.Set(reflect.MakeSlice(v.Type(), 1, 1))
		fillValue(v.Index(0))
	case reflect.Map:
		element := reflect.New(v.Type().Elem()).Elem()
		fillValue(element)
		v.Set(reflect.MakeMap(v.Type()))
		v.SetMapIndex(reflect.ValueOf("key"), element)
	case reflect.Pointer:
		v.Set(reflect.New(v.Type().Elem()))
		fillValue(v.Elem())
	case reflect.Interface:
		v.Set(reflect.ValueOf("value"))
	case reflect.String:
		v.SetString("text")
	case reflect.Bool:
		v.SetBool(true)
	default:
		v.Set(reflect.ValueOf(1).Convert(v.Type()))
	}
}

// reportShared names every slice, map and pointer two equal values have in common.
func reportShared(t *testing.T, path string, a, b reflect.Value) {
	t.Helper()
	switch a.Kind() {
	case reflect.Struct:
		for i := range a.NumField() {
			reportShared(t, path+"."+a.Type().Field(i).Name, a.Field(i), b.Field(i))
		}
		return
	case reflect.Slice, reflect.Map, reflect.Pointer:
	default:
		return
	}

	if a.IsNil() {
		return
	}
	if a.Pointer() == b.Pointer() {
		t.Errorf("%s is shared", path)
	}

	switch a.Kind() {
	case reflect.Slice:
		reportShared(t, path+"[0]", a.Index(0), b.Index(0))
	case reflect.Map:
		key := a.MapKeys()[0]
		reportShared(t, path+"[key]", a.MapIndex(key), b.MapIndex(key))
	case reflect.Pointer:
		reportShared(t, path, a.Elem(), b.Elem())
	}
}
