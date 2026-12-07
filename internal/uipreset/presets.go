// Package uipreset defines the UI choices shared by app and resource generation.
package uipreset

// Default selects the minimal, headless frontend.
const Default = "minimal"

// Choices returns the supported UI presets in help-text order.
func Choices() []string {
	return []string{Default, "mui"}
}
