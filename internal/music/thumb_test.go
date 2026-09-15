package music

import "testing"

func TestVideoID(t *testing.T) {
	for _, tc := range []struct{ path, want string }{
		{"https://www.youtube.com/watch?v=dQw4w9WgXcQ", "dQw4w9WgXcQ"},
		{"https://youtube.com/watch?v=abc_-123", "abc_-123"},
		{"https://m.youtube.com/watch?v=abc123", "abc123"},
		{"https://youtu.be/dQw4w9WgXcQ", "dQw4w9WgXcQ"},
		{"https://example.com/song.mp3", ""},
		{"/local/file.mp3", ""},
		{"", ""},
		// The ID becomes a cache filename, so anything path-shaped is rejected.
		{"https://www.youtube.com/watch?v=../../../etc/passwd", ""},
		{"https://www.youtube.com/watch?v=a/b", ""},
	} {
		if got := VideoID(tc.path); got != tc.want {
			t.Errorf("VideoID(%q) = %q, want %q", tc.path, got, tc.want)
		}
	}
}
