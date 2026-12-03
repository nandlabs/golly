package validator

import (
	"fmt"
	"reflect"
	"regexp"
	"strconv"
	"unicode/utf8"
)

/**
Numerical Type Constraints
*/

func minVal(field field, param string) error {
	return checkMin(field, param, false)
}

func maxVal(field field, param string) error {
	return checkMax(field, param, false)
}

func exclusiveMin(field field, param string) error {
	return checkMin(field, param, true)
}

func exclusiveMax(field field, param string) error {
	return checkMax(field, param, true)
}

func multipleOf(field field, param string) error {
	// TODO : works only for int as of now
	switch field.typ.Kind() {
	case reflect.Int:
		in, _ := field.value.Interface().(int)
		c, err := convertInt(param, 0)
		cInt := int(c)
		if err != nil {
			return err
		}
		valid := in%cInt == 0
		if !valid {
			return fmt.Errorf(ErrMultipleOf, field.name)
		}
	default:
		return fmt.Errorf(ErrInvalidValidationForField, field.name)
	}
	return nil
}

/**
String Type Constraints
*/

func notnull(field field, param string) error {
	switch field.typ.Kind() {
	case reflect.String:
		c, err := convertBool(param)
		if err != nil {
			return fmt.Errorf(ErrBadConstraint, "notnull", param, field.name)
		}
		if c {
			in, _ := field.value.Interface().(string)
			if in == "" {
				return fmt.Errorf(ErrNotNull, field.name)
			}
		}
	default:
		return fmt.Errorf(ErrInvalidValidationForField, field.name)
	}
	return nil
}

// minLength and maxLength are inclusive and count characters (Unicode code
// points), as JSON Schema "minLength"/"maxLength" and XML Schema
// "minLength"/"maxLength" do.
func minLength(field field, param string) error {
	n, skip, err := stringLength(field, param, "min-length")
	if err != nil || skip {
		return err
	}
	if n.length < n.limit {
		return fmt.Errorf(ErrMinLength, field.name)
	}
	return nil
}

func maxLength(field field, param string) error {
	n, skip, err := stringLength(field, param, "max-length")
	if err != nil || skip {
		return err
	}
	if n.length > n.limit {
		return fmt.Errorf(ErrMaxLength, field.name)
	}
	return nil
}

type lengthCheck struct{ length, limit int }

// stringLength returns the character count of a string field and the limit
// in param. skip is true when the field is a nil pointer.
func stringLength(f field, param, rule string) (lengthCheck, bool, error) {
	v, ok := fieldValue(f)
	if !ok {
		return lengthCheck{}, true, nil
	}
	if v.Kind() != reflect.String {
		return lengthCheck{}, false, fmt.Errorf(ErrInvalidValidationForField, f.name)
	}
	limit, err := strconv.Atoi(param)
	if err != nil || limit < 0 {
		return lengthCheck{}, false, fmt.Errorf(ErrBadConstraint, rule, param, f.name)
	}
	return lengthCheck{length: utf8.RuneCountInString(v.String()), limit: limit}, false, nil
}

func pattern(field field, param string) error {
	switch field.typ.Kind() {
	case reflect.String:
		in, _ := field.value.Interface().(string)
		re, err := regexp.Compile(param)
		if err != nil {
			return fmt.Errorf(ErrBadConstraint, "pattern", param, field.name)
		}
		if !re.MatchString(in) {
			return fmt.Errorf(ErrPattern, field.name)
		}
	default:
		return fmt.Errorf(ErrInvalidValidationForField, field.name)
	}
	return nil
}

func enum(field field, param string) error {
	flag := false
	switch field.value.Kind() {
	case reflect.Int:
		input := field.value.Interface().(int)
		flag = checkIfEnumExists(strconv.Itoa(input), param, ",")
	case reflect.String:
		input := field.value.String()
		flag = checkIfEnumExists(input, param, ",")
	}

	if !flag {
		return fmt.Errorf(ErrEnums, field.name)
	}
	return nil
}
