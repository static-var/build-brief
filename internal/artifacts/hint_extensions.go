package artifacts

var hintExtensionsByFirstByte = buildHintExtensionIndex(hintExtensions)

func buildHintExtensionIndex(extensions []string) [256][]string {
	var index [256][]string
	for _, ext := range extensions {
		if len(ext) < 2 {
			continue
		}
		first := ext[1]
		if first >= 'A' && first <= 'Z' {
			first += 'a' - 'A'
		}
		index[first] = append(index[first], ext)
	}
	return index
}
