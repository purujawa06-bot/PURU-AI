package markers

import "testing"

func TestExtract(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want string
		ok   bool
	}{
		{
			name: "plain",
			in:   "# START\n## Objective\n- x\n# END",
			want: "## Objective\n- x",
			ok:   true,
		},
		{
			name: "preamble and postamble ignored",
			in:   "Sure, here it is:\n# START\nhello\n# END\nHope that helps!",
			want: "hello",
			ok:   true,
		},
		{
			name: "case insensitive and no space",
			in:   "#start\nhello\n#end",
			want: "hello",
			ok:   true,
		},
		{
			name: "wrapping code fence stripped",
			in:   "# START\n```markdown\nhello\n```\n# END",
			want: "hello",
			ok:   true,
		},
		{
			name: "crlf",
			in:   "pre\r\n# START\r\nhello\r\n# END\r\npost",
			want: "hello",
			ok:   true,
		},
		{
			name: "missing start",
			in:   "hello\n# END",
			ok:   false,
		},
		{
			name: "missing end",
			in:   "# START\nhello",
			ok:   false,
		},
		{
			name: "end before start",
			in:   "# END\nhello\n# START",
			ok:   false,
		},
		{
			name: "empty body",
			in:   "# START\n# END",
			want: "",
			ok:   true,
		},
	}
	for _, tc := range cases {
		got, ok := Extract(tc.in)
		if ok != tc.ok || got != tc.want {
			t.Errorf("%s: Extract() = %q, %v; want %q, %v", tc.name, got, ok, tc.want, tc.ok)
		}
	}
}
