package region_test

import (
	"fmt"

	"recursiveai.org/go/oneplatform/region"
)

func ExampleCurrent() {
	s := region.Current()
	fmt.Println(s.Territory, s.Units)
}
