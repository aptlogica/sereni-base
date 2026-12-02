package csvutil_test

import (
	"strings"
	"testing"

	"github.com/aptlogica/sereni-base/internal/utils/csvutil"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestDetectDelimiter(t *testing.T) {
	cases := []struct {
		name   string
		header string
		want   rune
	}{
		{"comma", "a,b,c", ','},
		{"semicolon", "a;b;c", ';'},
		{"tab", "a\tb\tc", '\t'},
		{"pipe", "a|b|c", '|'},
		{"single column", "name", ','},
		{"empty", "", ','},
		{"tie goes to comma", "a,b;c", ','},
		{"quoted comma ignored", `"Name, full";"Age"`, ';'},
		{"bom dropped", "\xEF\xBB\xBFa;b", ';'},
		{"only first line counts", "a;b\n1,2,3,4", ';'},
		{"crlf", "a|b\r\n1,2,3", '|'},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			assert.Equal(t, c.want, csvutil.DetectDelimiter([]byte(c.header)))
		})
	}
}

func TestOpenReader_SameRowsForEveryDelimiter(t *testing.T) {
	want := [][]string{{"name", "city"}, {"Ann", "Pune, MH"}, {"Bob", ""}}
	for _, d := range []string{",", ";", "\t", "|"} {
		in := "name" + d + "city\nAnn" + d + "\"Pune, MH\"\nBob" + d + "\n"
		r, err := csvutil.OpenReader(strings.NewReader(in))
		require.NoError(t, err)
		got, err := r.ReadAll()
		require.NoError(t, err)
		assert.Equal(t, want, got, "delimiter %q", d)
	}
}

func TestOpenReader_BOMAndRaggedRows(t *testing.T) {
	r, err := csvutil.OpenReader(strings.NewReader("\xEF\xBB\xBFa;b;c\n1;2\n"))
	require.NoError(t, err)
	got, err := r.ReadAll()
	require.NoError(t, err)
	assert.Equal(t, [][]string{{"a", "b", "c"}, {"1", "2"}}, got)
}
