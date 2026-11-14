package tgclient

import (
	"path/filepath"
	"runtime"
	"testing"
)

// TestFFmpegLocation khoá cách dựng cờ --ffmpeg-location cho yt-dlp.
//
// Bối cảnh: trước đây code không truyền cờ này, nên yt-dlp tự dò ffmpeg trong
// PATH. Khi ffmpeg không nằm trong PATH (image Docker, hoặc binary đặt trong
// .run/bin như máy dev) yt-dlp báo "ERROR: ffmpeg not found" và tác vụ chết mà
// log của ta không nói gì. Test này giữ cho cfg.FFMPEGPath luôn là nguồn duy
// nhất quyết định ffmpeg nào được dùng.
func TestFFmpegLocation(t *testing.T) {
	sep := string(filepath.Separator)

	cases := []struct {
		name       string
		ffmpegPath string
		want       string
		why        string
	}{
		{
			name:       "tắt bằng disabled",
			ffmpegPath: "disabled",
			want:       "",
			why:        "ffmpeg tắt thì không được thêm cờ",
		},
		{
			name:       "tắt bằng disable",
			ffmpegPath: "disable",
			want:       "",
			why:        "chấp nhận cả hai cách viết như phần còn lại của code",
		},
		{
			name:       "rỗng",
			ffmpegPath: "",
			want:       "",
			why:        "rỗng nghĩa là chưa cấu hình",
		},
		{
			name:       "chỉ khoảng trắng",
			ffmpegPath: "   ",
			want:       "",
			why:        "khoảng trắng không phải đường dẫn",
		},
		{
			name:       "đường dẫn tuyệt đối",
			ffmpegPath: sep + "opt" + sep + "bin" + sep + "ffmpeg",
			want:       sep + "opt" + sep + "bin",
			why:        "phải trả về thư mục chứa binary, không phải chính binary",
		},
		{
			name:       "đường dẫn tuyệt đối có .exe",
			ffmpegPath: sep + "tmp" + sep + "ffmpeg.exe",
			want:       sep + "tmp",
			why:        "Windows: bỏ tên file, giữ thư mục",
		},
		{
			name:       "đường dẫn lồng nhiều cấp",
			ffmpegPath: sep + "a" + sep + "b" + sep + "c" + sep + "ffmpeg",
			want:       sep + "a" + sep + "b" + sep + "c",
			why:        "chỉ bỏ một cấp cuối",
		},
		{
			name:       "tên trần",
			ffmpegPath: "ffmpeg",
			want:       "",
			why:        "tên trần để yt-dlp tự tìm trong PATH",
		},
		{
			name:       "tên trần có .exe",
			ffmpegPath: "ffmpeg.exe",
			want:       "",
			why:        "cùng lý do: không có thư mục để trỏ tới",
		},
		{
			name:       "có khoảng trắng thừa hai đầu",
			ffmpegPath: "  " + sep + "opt" + sep + "bin" + sep + "ffmpeg  ",
			want:       sep + "opt" + sep + "bin",
			why:        "phải TrimSpace trước khi xử lý",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := ffmpegLocation(tc.ffmpegPath)
			if got != tc.want {
				t.Fatalf("ffmpegLocation(%q) = %q, muốn %q — %s",
					tc.ffmpegPath, got, tc.want, tc.why)
			}
		})
	}
}

// TestFFmpegLocationMatchesDir kiểm tra tính nhất quán: với một đường dẫn tuyệt
// đối, kết quả phải trùng filepath.Dir của chính nó để không tự chế quy tắc
// riêng lệch với filepath.
func TestFFmpegLocationMatchesDir(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("dùng separator của POSIX cho dễ đọc; Windows đã phủ ở test trên")
	}
	p := "/usr/local/bin/ffmpeg"
	if got, want := ffmpegLocation(p), filepath.Dir(p); got != want {
		t.Fatalf("ffmpegLocation(%q) = %q, muốn %q", p, got, want)
	}
}
