package reducer

import "bytes"

// parseFastJUnitSuite decodes common passing/skipped Gradle JUnit XML reports
// without encoding/xml token allocations. Any failure, error, namespace,
// entity, comment, non-ASCII byte, or non-trivial element returns ok=false so
// the caller falls back to xml.Unmarshal for exact error and edge-case parity.
func parseFastJUnitSuite(data []byte) (passed, skipped int, ok bool) {
	n := len(data)
	i := skipXMLWS(data, 0)
	if i >= n {
		return 0, 0, false
	}

	// Optional <?xml ...?> declaration. Only accept UTF-8 or omitted encoding;
	// non-UTF-8 declarations must fall back to xml.Unmarshal (which rejects them).
	if bytes.HasPrefix(data[i:], []byte("<?xml")) && i+5 < n && isXMLWS(data[i+5]) {
		end := bytes.Index(data[i+5:], []byte("?>"))
		if end < 0 {
			return 0, 0, false
		}
		decl := data[i+5 : i+5+end]
		if !isSafeUTF8XMLDecl(decl) {
			return 0, 0, false
		}
		i = skipXMLWS(data, i+5+end+2)
	}

	// Root element must be <testsuite ...> or <testsuite .../>.
	if i >= n || data[i] != '<' {
		return 0, 0, false
	}
	rootName, next, selfClosing, ok := scanStartTag(data, i)
	if !ok || !bytes.Equal(rootName, []byte("testsuite")) {
		return 0, 0, false
	}
	i = next
	if selfClosing {
		return 0, 0, skipXMLWS(data, i) == n
	}

	for {
		i = skipXMLWS(data, i)
		if i >= n || data[i] != '<' {
			return 0, 0, false
		}
		if i+1 < n && data[i+1] == '/' {
			endName, next, ok := scanEndTag(data, i)
			if !ok || !bytes.Equal(endName, []byte("testsuite")) {
				return 0, 0, false
			}
			return passed, skipped, skipXMLWS(data, next) == n
		}

		name, next, selfClosing, ok := scanStartTag(data, i)
		if !ok {
			return 0, 0, false
		}
		i = next

		switch {
		case bytes.Equal(name, []byte("testcase")):
			if selfClosing {
				passed++
				continue
			}
			isSkipped, next, ok := scanFastTestCaseBody(data, i)
			if !ok {
				return 0, 0, false
			}
			if isSkipped {
				skipped++
			} else {
				passed++
			}
			i = next

		case bytes.Equal(name, []byte("properties")):
			if selfClosing {
				continue
			}
			next, ok := skipSimpleProperties(data, i)
			if !ok {
				return 0, 0, false
			}
			i = next

		case bytes.Equal(name, []byte("system-out")), bytes.Equal(name, []byte("system-err")):
			if selfClosing {
				continue
			}
			next, ok := skipSystemStream(data, i, name)
			if !ok {
				return 0, 0, false
			}
			i = next

		default:
			return 0, 0, false
		}
	}
}

func scanFastTestCaseBody(data []byte, i int) (isSkipped bool, next int, ok bool) {
	n := len(data)
	for {
		i = skipXMLWS(data, i)
		if i >= n || data[i] != '<' {
			return false, 0, false
		}
		if i+1 < n && data[i+1] == '/' {
			endName, after, ok := scanEndTag(data, i)
			if !ok || !bytes.Equal(endName, []byte("testcase")) {
				return false, 0, false
			}
			return isSkipped, after, true
		}
		name, after, selfClosing, ok := scanStartTag(data, i)
		if !ok {
			return false, 0, false
		}
		if bytes.Equal(name, []byte("skipped")) {
			isSkipped = true
			if selfClosing {
				i = after
				continue
			}
			after = skipXMLWS(data, after)
			if after+1 >= n || data[after] != '<' || data[after+1] != '/' {
				return false, 0, false
			}
			endName, afterEnd, ok := scanEndTag(data, after)
			if !ok || !bytes.Equal(endName, []byte("skipped")) {
				return false, 0, false
			}
			i = afterEnd
			continue
		}
		if bytes.Equal(name, []byte("system-out")) || bytes.Equal(name, []byte("system-err")) {
			if selfClosing {
				i = after
				continue
			}
			afterStream, ok := skipSystemStream(data, after, name)
			if !ok {
				return false, 0, false
			}
			i = afterStream
			continue
		}
		// Any failure, error, or unrecognized child falls back to encoding/xml.
		return false, 0, false
	}
}

func skipSimpleProperties(data []byte, i int) (int, bool) {
	n := len(data)
	for {
		i = skipXMLWS(data, i)
		if i >= n || data[i] != '<' {
			return 0, false
		}
		if i+1 < n && data[i+1] == '/' {
			endName, after, ok := scanEndTag(data, i)
			if !ok || !bytes.Equal(endName, []byte("properties")) {
				return 0, false
			}
			return after, true
		}
		name, after, selfClosing, ok := scanStartTag(data, i)
		if !ok || !bytes.Equal(name, []byte("property")) || !selfClosing {
			return 0, false
		}
		i = after
	}
}

func skipSystemStream(data []byte, i int, tag []byte) (int, bool) {
	n := len(data)
	for i < n {
		if data[i] == '<' {
			if bytes.HasPrefix(data[i:], []byte("<![CDATA[")) {
				end := bytes.Index(data[i+9:], []byte("]]>"))
				if end < 0 {
					return 0, false
				}
				if !isPlainASCIIXMLText(data[i+9 : i+9+end]) {
					return 0, false
				}
				i += 9 + end + 3
				continue
			}
			if i+1 < n && data[i+1] == '/' {
				endName, after, ok := scanEndTag(data, i)
				if !ok || !bytes.Equal(endName, tag) {
					return 0, false
				}
				return after, true
			}
			return 0, false
		}
		// Reject &, the forbidden ]]> sequence, non-ASCII, or invalid XML
		// control chars so encoding/xml validates them. Ordinary ']' stays fast.
		c := data[i]
		if c == '&' || (c == ']' && bytes.HasPrefix(data[i:], []byte("]]>"))) || !isValidFastXMLChar(c) {
			return 0, false
		}
		i++
	}
	return 0, false
}

func scanStartTag(data []byte, i int) (name []byte, next int, selfClosing bool, ok bool) {
	n := len(data)
	if i >= n || data[i] != '<' {
		return nil, 0, false, false
	}
	i++
	start := i
	if i >= n || !isASCIIXMLNameStart(data[i]) {
		return nil, 0, false, false
	}
	i++
	for i < n && isASCIIXMLNameChar(data[i]) {
		i++
	}
	name = data[start:i]

	// Parse zero or more attributes.
	for {
		wsStart := i
		i = skipXMLWS(data, i)
		if i >= n {
			return nil, 0, false, false
		}
		if data[i] == '>' {
			return name, i + 1, false, true
		}
		if data[i] == '/' {
			if i+1 < n && data[i+1] == '>' {
				return name, i + 2, true, true
			}
			return nil, 0, false, false
		}
		// Attributes must be preceded by whitespace.
		if i == wsStart {
			return nil, 0, false, false
		}
		if !isASCIIXMLNameStart(data[i]) {
			return nil, 0, false, false
		}
		i++
		for i < n && isASCIIXMLNameChar(data[i]) {
			i++
		}
		i = skipXMLWS(data, i)
		if i >= n || data[i] != '=' {
			return nil, 0, false, false
		}
		i = skipXMLWS(data, i+1)
		if i >= n || (data[i] != '"' && data[i] != '\'') {
			return nil, 0, false, false
		}
		quote := data[i]
		i++
		for i < n && data[i] != quote {
			c := data[i]
			if c == '<' || c == '&' || !isValidFastXMLChar(c) {
				return nil, 0, false, false
			}
			i++
		}
		if i >= n {
			return nil, 0, false, false
		}
		i++ // consume closing quote
	}
}

func scanEndTag(data []byte, i int) (name []byte, next int, ok bool) {
	n := len(data)
	if i+2 >= n || data[i] != '<' || data[i+1] != '/' {
		return nil, 0, false
	}
	i += 2
	start := i
	if i >= n || !isASCIIXMLNameStart(data[i]) {
		return nil, 0, false
	}
	i++
	for i < n && isASCIIXMLNameChar(data[i]) {
		i++
	}
	name = data[start:i]
	i = skipXMLWS(data, i)
	if i >= n || data[i] != '>' {
		return nil, 0, false
	}
	return name, i + 1, true
}

func isXMLWS(c byte) bool {
	return c == ' ' || c == '\t' || c == '\r' || c == '\n'
}

func skipXMLWS(data []byte, i int) int {
	for i < len(data) && isXMLWS(data[i]) {
		i++
	}
	return i
}

func isASCIIXMLNameStart(c byte) bool {
	return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || c == '_'
}

func isASCIIXMLNameChar(c byte) bool {
	return isASCIIXMLNameStart(c) || (c >= '0' && c <= '9') || c == '-' || c == '.'
}

func isValidFastXMLChar(c byte) bool {
	return (c >= 0x20 && c < 0x80) || c == '\t' || c == '\n' || c == '\r'
}

func isPlainASCIIXMLText(data []byte) bool {
	for _, c := range data {
		if !isValidFastXMLChar(c) {
			return false
		}
	}
	return true
}

func isSafeUTF8XMLDecl(decl []byte) bool {
	if !isPlainASCIIXMLText(decl) || bytes.IndexByte(decl, '<') >= 0 || bytes.IndexByte(decl, '&') >= 0 {
		return false
	}
	i := 0
	for i < len(decl) {
		wsStart := i
		i = skipXMLWS(decl, i)
		if i >= len(decl) {
			break
		}
		if i == wsStart {
			return false
		}
		start := i
		if !isASCIIXMLNameStart(decl[i]) {
			return false
		}
		i++
		for i < len(decl) && isASCIIXMLNameChar(decl[i]) {
			i++
		}
		name := decl[start:i]
		i = skipXMLWS(decl, i)
		if i >= len(decl) || decl[i] != '=' {
			return false
		}
		i = skipXMLWS(decl, i+1)
		if i >= len(decl) || (decl[i] != '"' && decl[i] != '\'') {
			return false
		}
		quote := decl[i]
		i++
		valStart := i
		for i < len(decl) && decl[i] != quote {
			i++
		}
		if i >= len(decl) {
			return false
		}
		val := decl[valStart:i]
		i++
		switch string(name) {
		case "version":
			if !bytes.Equal(val, []byte("1.0")) {
				return false
			}
		case "encoding":
			if !bytes.EqualFold(val, []byte("utf-8")) {
				return false
			}
		case "standalone":
			if !bytes.Equal(val, []byte("yes")) && !bytes.Equal(val, []byte("no")) {
				return false
			}
		default:
			return false
		}
	}
	return true
}
