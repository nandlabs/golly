package validator_test

import (
	"sync"
	"testing"

	"oss.nandlabs.io/golly/codec/validator"
)

type concA struct {
	Name string `constraints:"min-length=5"`
}

type concB struct {
	N int `constraints:"min=10"`
}

type concInner struct {
	Code string `constraints:"min-length=3"`
}

type concMiddle struct {
	concInner
	Label string `constraints:"max-length=4"`
}

type concOuter struct {
	First string `constraints:"min-length=1"`
	concMiddle
}

// One validator shared by many goroutines must give each call its own
// result. Run with -race.
func TestValidatorConcurrentUse(t *testing.T) {
	for name, sv := range map[string]*validator.StructValidator{
		"plain":  validator.NewStructValidator(),
		"cached": validator.NewStructValidatorWithCache(),
	} {
		t.Run(name, func(t *testing.T) {
			var wg sync.WaitGroup
			errs := make(chan string, 1000)
			for i := 0; i < 100; i++ {
				wg.Add(4)
				go func() {
					defer wg.Done()
					if err := sv.Validate(concA{"longenough"}); err != nil {
						errs <- "valid concA rejected: " + err.Error()
					}
				}()
				go func() {
					defer wg.Done()
					if sv.Validate(concA{"ab"}) == nil {
						errs <- "invalid concA accepted"
					}
				}()
				go func() {
					defer wg.Done()
					if err := sv.Validate(&concB{50}); err != nil {
						errs <- "valid concB rejected: " + err.Error()
					}
				}()
				go func() {
					defer wg.Done()
					if sv.Validate(concB{1}) == nil {
						errs <- "invalid concB accepted"
					}
				}()
			}
			wg.Wait()
			close(errs)
			for e := range errs {
				t.Error(e)
				break
			}
		})
	}
}

func TestValidatorPointersAndNonStructs(t *testing.T) {
	sv := validator.NewStructValidator()
	if err := sv.Validate(&concA{"ab"}); err == nil {
		t.Error("pointer to invalid struct accepted")
	}
	var nilPtr *concA
	for name, v := range map[string]interface{}{"nil": nil, "nil pointer": nilPtr, "map": map[string]int{}, "int": 3} {
		if err := sv.Validate(v); err == nil {
			t.Errorf("%s: expected an error", name)
		}
	}
}

// Fields of structs embedded two levels deep are read from the right place.
func TestValidatorNestedEmbedding(t *testing.T) {
	sv := validator.NewStructValidatorWithCache()
	ok := concOuter{First: "xy", concMiddle: concMiddle{concInner: concInner{Code: "abcd"}, Label: "ab"}}
	if err := sv.Validate(ok); err != nil {
		t.Errorf("valid nested value rejected: %v", err)
	}
	badInner := ok
	badInner.Code = "a"
	if err := sv.Validate(badInner); err == nil || err.Error() != "min-length validation failed for field Code" {
		t.Errorf("inner field: got %v", err)
	}
	badMiddle := ok
	badMiddle.Label = "too long"
	if err := sv.Validate(badMiddle); err == nil || err.Error() != "max-length validation failed for field Label" {
		t.Errorf("middle field: got %v", err)
	}
}
