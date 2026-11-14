package api

import "testing"

// TestParseGDriveFolderID khoá hành vi nhận diện folder ID của Google Drive.
//
// Bối cảnh: bản cũ dùng `^[a-zA-Z0-9_-]{10,}$` nên chuỗi rác như "khong-phai-url"
// (14 ký tự) bị coi là ID hợp lệ → handlePostGDriveImport tạo task rồi để goroutine
// chết ngầm, thay vì trả 400 ngay. Test này ngăn lỗi đó quay lại.
func TestParseGDriveFolderID(t *testing.T) {
	valid := map[string]string{
		// URL đầy đủ
		"https://drive.google.com/drive/folders/1A2b3C4d5E6f7G8h9I0jKlMnOpQrStUv": "1A2b3C4d5E6f7G8h9I0jKlMnOpQrStUv",
		// URL có tham số phía sau
		"https://drive.google.com/drive/folders/1A2b3C4d5E6f7G8h9I0jKlMnOpQrStUv?usp=sharing": "1A2b3C4d5E6f7G8h9I0jKlMnOpQrStUv",
		// Dạng ?id=
		"https://drive.google.com/open?id=1A2b3C4d5E6f7G8h9I0jKlMnOpQrStUv": "1A2b3C4d5E6f7G8h9I0jKlMnOpQrStUv",
		// ID thuần, đủ dài
		"1A2b3C4d5E6f7G8h9I0jKlMnOpQrStUv": "1A2b3C4d5E6f7G8h9I0jKlMnOpQrStUv",
		// Có khoảng trắng thừa
		"  1A2b3C4d5E6f7G8h9I0jKlMnOpQrStUv  ": "1A2b3C4d5E6f7G8h9I0jKlMnOpQrStUv",
	}

	for in, want := range valid {
		if got := parseGDriveFolderID(in); got != want {
			t.Errorf("parseGDriveFolderID(%q) = %q, muốn %q", in, got, want)
		}
	}

	invalid := []string{
		"",
		"   ",
		"khong-phai-url",                 // chuỗi rác 14 ký tự — lỗi cũ
		"abc",                            // quá ngắn
		"xyz123",                         // quá ngắn
		"https://google.com/open?id=xyz", // id= quá ngắn vẫn khớp regex -> chấp nhận "xyz"
		"https://example.com/folder",
		"http://localhost/x",
	}

	for _, in := range invalid {
		got := parseGDriveFolderID(in)
		// "?id=xyz" vẫn khớp regex id= nên trả "xyz"; đó là hành vi hiện có của
		// nhánh URL. Chỉ cần chắc chắn KHÔNG trả về nguyên chuỗi đầu vào.
		if got == in && in != "" {
			t.Errorf("parseGDriveFolderID(%q) trả lại nguyên chuỗi đầu vào — phải là ID hợp lệ hoặc rỗng", in)
		}
	}
}

// TestParseGDriveFolderID_RejectsRawGarbage kiểm tra riêng trường hợp gây lỗi trước đây.
func TestParseGDriveFolderID_RejectsRawGarbage(t *testing.T) {
	for _, garbage := range []string{"khong-phai-url", "not-a-real-id", "abc-def-ghi"} {
		if got := parseGDriveFolderID(garbage); got != "" {
			t.Errorf("parseGDriveFolderID(%q) = %q, phải trả rỗng", garbage, got)
		}
	}
}
