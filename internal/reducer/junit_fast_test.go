package reducer

import (
	"encoding/xml"
	"testing"
)

func referenceJUnitCounts(data []byte) (passed, skipped, failed int, err error) {
	var suite junitTestSuite
	if err := xml.Unmarshal(data, &suite); err != nil {
		return 0, 0, 0, err
	}
	for _, tc := range suite.TestCases {
		failure := tc.Failure
		if failure == nil {
			failure = tc.Error
		}
		if failure == nil && tc.Skipped {
			skipped++
		} else if failure == nil {
			passed++
		} else {
			failed++
		}
	}
	return passed, skipped, failed, nil
}

func TestParseFastJUnitSuiteMatchesXMLUnmarshal(t *testing.T) {
	cases := []struct {
		name     string
		xml      string
		wantFast bool
	}{
		{
			name:     "empty self-closing suite",
			xml:      `<testsuite name="Empty"/>`,
			wantFast: true,
		},
		{
			name: "passing and skipped with properties and cdata",
			xml: `<?xml version="1.0" encoding="UTF-8"?>
<testsuite name="com.example.AppTest" tests="4" skipped="2" failures="0" errors="0">
  <properties>
    <property name="java.version" value="21"/>
  </properties>
  <testcase classname="com.example.AppTest" name="ok1" time="0.01"/>
  <testcase classname="com.example.AppTest" name="ok2" time="0.02"><system-out><![CDATA[hello]]></system-out></testcase>
  <testcase classname="com.example.AppTest" name="skip1" time="0"><skipped/></testcase>
  <testcase classname="com.example.AppTest" name="skip2" time="0"><skipped message="disabled"></skipped></testcase>
  <system-out><![CDATA[suite output]]></system-out>
  <system-err><![CDATA[]]></system-err>
</testsuite>
`,
			wantFast: true,
		},
		{
			name:     "xml decl without encoding",
			xml:      `<?xml version="1.0"?><testsuite><testcase name="a"/></testsuite>`,
			wantFast: true,
		},
		{
			name:     "failure falls back",
			xml:      `<testsuite><testcase name="a"><failure message="boom">trace</failure></testcase></testsuite>`,
			wantFast: false,
		},
		{
			name:     "error falls back",
			xml:      `<testsuite><testcase name="a"><error message="boom"/></testcase></testsuite>`,
			wantFast: false,
		},
		{
			name:     "skipped plus failure falls back",
			xml:      `<testsuite><testcase name="a"><skipped/><failure message="boom"/></testcase></testsuite>`,
			wantFast: false,
		},
		{
			name:     "non-utf8 encoding falls back for xml.Unmarshal rejection",
			xml:      `<?xml version="1.0" encoding="ISO-8859-1"?><testsuite><testcase name="a"/></testsuite>`,
			wantFast: false,
		},
		{
			name:     "non-ascii attribute falls back",
			xml:      `<testsuite><testcase name="café"/></testsuite>`,
			wantFast: false,
		},
		{
			name:     "entity in attribute falls back",
			xml:      `<testsuite><testcase name="a &amp; b"/></testsuite>`,
			wantFast: false,
		},
		{
			name:     "malformed unclosed tag falls back",
			xml:      `<testsuite><testcase name="a">`,
			wantFast: false,
		},
		{
			name:     "mismatched end tag falls back",
			xml:      `<testsuite><testcase name="a"/></testsuites>`,
			wantFast: false,
		},
		{
			name:     "trailing garbage falls back",
			xml:      `<testsuite><testcase name="a"/></testsuite>junk`,
			wantFast: false,
		},
		{
			name:     "missing attribute separator falls back",
			xml:      `<testsuite><testcase name="a"time="0.1"/></testsuite>`,
			wantFast: false,
		},
		{
			name:     "non-utf8 decl missing whitespace falls back",
			xml:      `<?xml version="1.0"encoding="UTF-8"?><testsuite/>`,
			wantFast: false,
		},
		{
			name:     "ordinary closing brackets in system-out stay on fast path",
			xml:      `<testsuite><testcase name="ok"/><system-out>[INFO] done [1/1]</system-out></testsuite>`,
			wantFast: true,
		},
		{
			name:     "forbidden cdata end sequence outside cdata falls back",
			xml:      `<testsuite><testcase name="ok"/><system-out>bad ]]> sequence</system-out></testsuite>`,
			wantFast: false,
		},
		{
			name:     "xml comment falls back",
			xml:      `<!-- comment --><testsuite><testcase name="a"/></testsuite>`,
			wantFast: false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			data := []byte(tc.xml)
			passed, skipped, ok := parseFastJUnitSuite(data)
			if ok != tc.wantFast {
				t.Fatalf("parseFastJUnitSuite ok=%v, want %v", ok, tc.wantFast)
			}
			if !ok {
				return
			}
			refPassed, refSkipped, refFailed, err := referenceJUnitCounts(data)
			if err != nil {
				t.Fatalf("fast path accepted XML that xml.Unmarshal rejected: %v", err)
			}
			if refFailed != 0 || passed != refPassed || skipped != refSkipped {
				t.Fatalf("mismatch: fast=(%d,%d) ref=(%d,%d,failed=%d)", passed, skipped, refPassed, refSkipped, refFailed)
			}
		})
	}
}

func FuzzParseFastJUnitSuite(f *testing.F) {
	f.Add([]byte(`<testsuite><testcase name="ok"/></testsuite>`))
	f.Add([]byte(`<?xml version="1.0" encoding="UTF-8"?><testsuite><properties><property name="k" value="v"/></properties><testcase name="s"><skipped/></testcase><system-out><![CDATA[hi]]></system-out></testsuite>`))
	f.Add([]byte(`<?xml version="1.0" encoding="ISO-8859-1"?><testsuite><testcase name="ok"/></testsuite>`))
	f.Add([]byte(`<testsuite><testcase name="bad"><failure/></testcase></testsuite>`))
	f.Fuzz(func(t *testing.T, data []byte) {
		passed, skipped, ok := parseFastJUnitSuite(data)
		if !ok {
			return
		}
		refPassed, refSkipped, refFailed, err := referenceJUnitCounts(data)
		if err != nil {
			t.Fatalf("fast path accepted invalid XML %q: %v", data, err)
		}
		if refFailed != 0 || passed != refPassed || skipped != refSkipped {
			t.Fatalf("mismatch for %q: fast=(%d,%d) ref=(%d,%d,failed=%d)", data, passed, skipped, refPassed, refSkipped, refFailed)
		}
	})
}
