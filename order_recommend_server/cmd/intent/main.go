package main

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"

	"personal-ai-assistant/internal/usecase/intent"
)

func main() {
	text := strings.Join(os.Args[1:], " ")
	result := intent.Parse(text)
	encoded, err := json.MarshalIndent(result, "", "  ")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	fmt.Println(string(encoded))
}
