# Spell checking

```go
package main

import (
	"errors"
	"fmt"
	"log"

	"recursiveai.org/go/oneplatform/spelling"
)

func main() {
	c, err := spelling.New(spelling.WithLanguage("en-US"))
	if errors.Is(err, spelling.ErrUnavailable) {
		log.Fatal("no checker for this language: ", err)
	}
	if err != nil {
		log.Fatal(err)
	}
	defer c.Close()

	text := "Ths is a sentence."
	ranges, err := c.Check(text)
	if err != nil {
		log.Fatal(err)
	}
	for _, r := range ranges {
		better, err := c.Suggest(text[r.Start:r.End], 5)
		if err != nil {
			log.Fatal(err)
		}
		fmt.Println(text[r.Start:r.End], better)
	}
}
```

Ranges are byte offsets. `Ignore` accepts a word while the checker lives; `Add` also saves it when you give `WithWordList(path)`. Words are kept by your program, not added to the system's dictionary.

| System | Checker |
|---|---|
| Windows, macOS | the system's, and installed Hunspell dictionaries for languages it lacks |
| Linux | installed Hunspell dictionaries |
| Browser | none for programs |

`WithDictionaryDirs` brings your own `.aff` and `.dic` files, which work the same everywhere. On macOS use a checker from the main thread.
