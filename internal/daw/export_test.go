package daw

import "testing"

func MustASCII(t *testing.T, value any) []byte {
	body, err := asciiJSON(value)
	if err != nil {
		if t == nil {
			panic(err)
		}
		t.Fatal(err)
	}
	return body
}

func KindOfTextForTest(readout string) string { return KindOfText(readout) }
