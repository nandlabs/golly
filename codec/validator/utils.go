package validator

import (
	"fmt"
	"reflect"
	"strconv"
	"strings"
)

/**
constraints conversion from string
*/

func convertInt(param string, bit int) (int64, error) {
	i, err := strconv.ParseInt(param, 0, bit)
	if err != nil {
		return 0, ErrConversionFailed
	}
	return i, nil
}

func convertUint(param string, bit int) (uint64, error) {
	i, err := strconv.ParseUint(param, 0, bit)
	if err != nil {
		return 0, ErrConversionFailed
	}
	return i, nil
}

func convertFloat(param string, bit int) (float64, error) {
	i, err := strconv.ParseFloat(param, bit)
	if err != nil {
		return 0, ErrConversionFailed
	}
	return i, nil
}

func convertBool(param string) (bool, error) {
	i, err := strconv.ParseBool(param)
	if err != nil {
		return false, ErrConversionFailed
	}
	return i, nil
}

// checkMin applies min (inclusive, as JSON Schema "minimum" and XML Schema
// "minInclusive") or exclusiveMin (strict, as "exclusiveMinimum" and
// "minExclusive").
func checkMin(field field, param string, isExclusive bool) error {
	cmp, skip, err := compareNumber(field, param, "checkMin")
	if err != nil || skip {
		return err
	}
	if isExclusive && cmp <= 0 {
		return fmt.Errorf(ErrExclusiveMin, field.name)
	}
	if !isExclusive && cmp < 0 {
		return fmt.Errorf(ErrMin, field.name)
	}
	return nil
}

// checkMax applies max (inclusive, as JSON Schema "maximum" and XML Schema
// "maxInclusive") or exclusiveMax (strict, as "exclusiveMaximum" and
// "maxExclusive").
func checkMax(field field, param string, isExclusive bool) error {
	cmp, skip, err := compareNumber(field, param, "checkMax")
	if err != nil || skip {
		return err
	}
	if isExclusive && cmp >= 0 {
		return fmt.Errorf(ErrExclusiveMax, field.name)
	}
	if !isExclusive && cmp > 0 {
		return fmt.Errorf(ErrMax, field.name)
	}
	return nil
}

// fieldValue returns the field's value, following pointers. ok is false for
// a nil pointer: an absent value has nothing to check.
func fieldValue(f field) (v reflect.Value, ok bool) {
	v = f.value
	for v.Kind() == reflect.Pointer || v.Kind() == reflect.Interface {
		if v.IsNil() {
			return v, false
		}
		v = v.Elem()
	}
	return v, v.IsValid()
}

// compareNumber compares the field's numeric value with param, parsed for the
// field's kind and size: -1, 0 or +1 for less, equal or greater. skip is true
// when the field is a nil pointer.
func compareNumber(f field, param, rule string) (cmp int, skip bool, err error) {
	v, ok := fieldValue(f)
	if !ok {
		return 0, true, nil
	}
	bad := func() error { return fmt.Errorf(ErrBadConstraint, rule, param, f.name) }
	switch v.Kind() {
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		bits := 0
		if v.Kind() != reflect.Int {
			bits = v.Type().Bits()
		}
		c, e := convertInt(param, bits)
		if e != nil {
			return 0, false, bad()
		}
		return compare3(v.Int() < c, v.Int() > c), false, nil
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
		bits := 0
		if v.Kind() != reflect.Uint && v.Kind() != reflect.Uintptr {
			bits = v.Type().Bits()
		}
		c, e := convertUint(param, bits)
		if e != nil {
			return 0, false, bad()
		}
		return compare3(v.Uint() < c, v.Uint() > c), false, nil
	case reflect.Float32, reflect.Float64:
		c, e := convertFloat(param, v.Type().Bits())
		if e != nil {
			return 0, false, bad()
		}
		return compare3(v.Float() < c, v.Float() > c), false, nil
	}
	return 0, false, fmt.Errorf(ErrInvalidValidationForField, f.name)
}

func compare3(less, greater bool) int {
	switch {
	case less:
		return -1
	case greater:
		return 1
	}
	return 0
}

func checkIfEnumExists(val string, param string, separator string) bool {
	params := strings.Split(param, separator)
	for _, en := range params {
		if val == en {
			return true
		}
	}
	return false
}
