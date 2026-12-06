package a11y_test

import (
	"fmt"

	"recursiveai.org/go/oneplatform/a11y"
)

func ExampleNode() {
	n := a11y.Node{ID: 7, Role: a11y.RoleSlider, Name: "Volume", Number: a11y.Float(5), Minimum: 0, Maximum: 10,
		States: a11y.StateFocusable | a11y.StateFocused, Actions: []a11y.Action{a11y.ActionIncrement}}
	fmt.Println(n.Role, n.States, n.HasRange(), n.HasAction(a11y.ActionPress))
	// Output: Slider Focusable|Focused true false
}

func ExampleParseRole() {
	r, ok := a11y.ParseRole("TabPanel")
	fmt.Println(r, ok, len(a11y.Roles()))
	// Output: TabPanel true 59
}
