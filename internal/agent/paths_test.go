package agent

import "testing"

func TestRelativePaths(t *testing.T) {
	const dir = "/tmp/my state/review-123/work/agy"
	const uri = "file:///tmp/my%20state/review-123/work/agy"
	for _, tc := range []struct{ text, want string }{
		{dir + "/main.go:104:8", "main.go:104:8"},
		{"位置：" + dir + "/src/代码.go:4", "位置：src/代码.go:4"},
		{"See `" + dir + "/old file.go:12`", "See `old file.go:12`"},
		{"[main.go](" + uri + "/main.go#L104-L116)", "[main.go](main.go#L104-L116)"},
		{"[plan](file://" + dir + "/docs/a%20plan.md#rollback)", "[plan](docs/a%20plan.md#rollback)"},
		{"[x](" + dir + "/x) and " + uri + "/y:3", "[x](x) and y:3"},
		{"cwd=" + dir, "cwd=."},
		{"[root](" + uri + "/)", "[root](.)"},
		{dir + "-tmp/test", dir + "-tmp/test"},
		{dir + ".other/file", dir + ".other/file"},
		{"/other" + dir + "/src", "/other" + dir + "/src"},
		{"https://example.com" + dir + "/main.go", "https://example.com" + dir + "/main.go"},
		{dir + "/../sibling", dir + "/../sibling"},
		{"file:///opt/other.go:42", "file:///opt/other.go:42"},
	} {
		r := Result{Review: tc.text, Warning: tc.text, Error: tc.text}
		r.RelativePaths(dir)
		if r.Review != tc.want || r.Warning != tc.want || r.Error != tc.want {
			t.Errorf("%q: got %q, want %q", tc.text, r.Review, tc.want)
		}
	}
}
