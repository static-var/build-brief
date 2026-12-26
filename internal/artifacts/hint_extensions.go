package artifacts

import "strings"

var hintExtensionsByFirstByte = buildHintExtensionIndex(hintExtensions)

func buildHintExtensionIndex(extensions []string) [256][]string {
	var index [256][]string
	for _, ext := range extensions {
		if len(ext) < 2 {
			continue
		}
		ext = strings.ToLower(ext)
		first := ext[1]
		index[first] = append(index[first], ext)
	}
	return index
}
