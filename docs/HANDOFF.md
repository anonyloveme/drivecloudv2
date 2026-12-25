# DriveCloud V2 — maintainer handoff

Tài liệu này là **bản bàn giao công khai, không chứa thông tin vận hành riêng**. Quy tắc công việc: [AGENTS.md](../AGENTS.md). Chuẩn phát hành và cập nhật: [RELEASING.md](RELEASING.md). Đọc `git log` và `git rev-parse HEAD` để biết mốc source mới nhất; không dùng handoff làm nguồn xác nhận production.

## Mốc nền và trạng thái

- Nhánh công bố nguồn: `master` của `anonyloveme/drivecloudv2`. Mốc nền `b736ebecb449d4d801639bb108a54de230b6750b` (DriveCloud V2: tested baseline, migration safety and tools); mốc source tiếp theo `d5a43bf775d8e7c12327c2fde462a1e60b877a8f` (bản sửa quyền riêng tư public system status và legacy setup, đã push). Các commit nguồn mới hơn phải được đối chiếu trực tiếp với Git, không ghi đè hoặc suy ra từ số version cũ.
- Bản sửa status đã qua test API/lease QR, full API regression, Go vet, Vue typecheck và build candidate ARM64 theo báo cáo tích hợp. Public status chỉ chứa các boolean routing; dữ liệu cấu hình/host riêng chỉ admin hoặc nội dung do đúng setup lease khai báo. Push nguồn không xác nhận deploy.
- Source V2 có SPA Vue 3, chia sẻ và nhận file, bộ công cụ xử lý tệp, các lớp bảo mật/phân quyền và migration SQLite có ledger. Đây là thông tin về mã nguồn; **không phải tuyên bố tất cả tính năng đang live hoặc đã chạy trên mọi nền tảng**.
- Hướng migration V1 → V2: CLI offline trên backup đã được cấp quyền, schema thêm không phá hủy, so sánh toàn bộ bản ghi gốc và key, giữ tham chiếu Telegram; bảo toàn/cách ly bất thường để review. Không dùng script nâng cấp legacy chưa qua gate thay thế quy trình này. Trạng thái production, backup, key, mount và tài khoản phải được xác minh trong phiên vận hành riêng.
- Bản check-only updater V2 và supervisor giao dịch cùng schema đã được nghiên cứu/kiểm thử cô lập; chưa phải tính năng apply production trên master khi lập tài liệu. Giao thức dự kiến được mô tả chính xác ở [RELEASING.md](RELEASING.md). Source commit hoặc một GitHub Release thông thường không làm hệ thống tự cập nhật.
- Không có bản phát hành V2 có chữ ký/được provision tin cậy nào được xác nhận chỉ bởi việc sửa tài liệu này. Chỉ ghi mốc “verified release”, “staging accepted” hoặc “deployed” khi có bằng chứng cho đúng commit/artifact/đích.

## Cách bàn giao mỗi thay đổi

Sau mỗi bước quan trọng, cập nhật mốc bằng dữ liệu công khai, không nhạy cảm (hoặc thay mục cũ bằng mốc mới). Gợi ý mẫu:

| Mục | Nội dung cần ghi |
|---|---|
| Source | Commit SHA, branch, phạm vi file thay đổi, commit message/PR nếu có |
| Vấn đề | Triệu chứng, nguyên nhân gốc, phương án sửa và regression test |
| Kiểm thử | Lệnh, môi trường/hệ kiến trúc, pass/fail/skipped; phân biệt test thật, giả lập, cross-build và kiểm tra chưa thực hiện |
| Artifact | Tên loại artifact, SHA-256, kích thước; chỉ dùng artifact được tạo từ source đã xác minh |
| Release | Sequence/version/release ID và trạng thái chữ ký/feed **nếu đã có bản được duyệt**; source-only nếu chưa phát hành |
| Rủi ro/công việc tiếp | Blocker cần xử lý, gate tiếp theo, điều kiện rollback (không ghi dữ liệu khách hoặc thông tin máy thật) |

Ghi lại các thất bại quan trọng và điều kiện tái hiện bằng fixture, không gắn nhãn “PASS” cho phần chưa chạy. Không giữ mật khẩu demo/temp, token, master key, DB thật, tên file riêng, storage ID, địa chỉ máy, đường dẫn triển khai nội bộ hoặc log của người dùng trong repo. Nếu thông tin xác thực từng xuất hiện trong lịch sử công khai và vẫn còn sử dụng, phải đổi/thu hồi qua quy trình riêng; việc xóa khỏi HEAD không làm lịch sử biến mất. Không tự force-rewrite lịch sử Git.

## Trước khi thao tác tiếp

1. Xác minh đúng repo/commit và kiểm tra thay đổi chưa commit.
2. Kiểm tra test và build frontend/Go theo chuẩn, giữ cache/tệp test ngoài source.
3. Với release hoặc migration, dừng ở gate chưa đạt; chỉ tiến hành public release/cutover khi có phê duyệt tương ứng.
4. Giữ lại bằng chứng liên quan trong handoff riêng được phép; khi báo cáo công khai chỉ chia sẻ kết quả đã lược bỏ thông tin nhạy cảm.
