# DriveCloud V2 — quy tắc làm việc cho agent

**Đọc file này trước khi sửa mã nguồn.** Đọc tiếp [docs/HANDOFF.md](docs/HANDOFF.md) để nắm trạng thái nguồn và [docs/RELEASING.md](docs/RELEASING.md) để build, kiểm thử và phát hành. Các tài liệu triển khai cũ chỉ để tham khảo; quy trình an toàn hiện tại trong hai file này được ưu tiên. Không suy ra hệ thống production đang dùng bản nào chỉ từ tài liệu hoặc branch.

## 1. Phạm vi dự án

DriveCloud V2 là kho tệp Telegram với Go backend và Vue 3/TypeScript/Vite SPA. Repo phân phối nguồn chính thức: `anonyloveme/drivecloudv2`, nhánh `master`.

- `web-next/`: SPA chính; hỗ trợ tiếng Việt mặc định và tiếng Anh, desktop/mobile, dark/light.
- `web/`: tài nguyên/template legacy vẫn được nhúng; chỉ sửa khi cần tương thích hoặc vá lỗi thật, không xây lại giao diện V1.
- `api/`, `database/`, `migration/`, `tgclient/`, `vault/`, `webdav/`, `s3/`, `ws/`: backend, phân quyền, lưu trữ và luồng dữ liệu.
- `cmd/`: các CLI. CLI migration hiện tại chỉ kiểm tra/bản sao offline; không phải lệnh tự động thay production.
- `docs/`: tài liệu công khai, không phải nơi lưu cấu hình/vận hành riêng tư.

## 2. Quy trình bắt buộc: sửa → kiểm thử → review → commit

1. Xác định yêu cầu, repo, branch, commit hiện tại và working tree. Dùng `git status --short`, `git rev-parse HEAD`, `git diff`. Không ghi đè thay đổi đang làm của người khác. Nếu đồng bộ từ GitHub, chỉ dùng origin đã xác minh và quyền được cấp; không force-push, không rewrite lịch sử chung.
2. Agent có thể chia luồng độc lập cho thiết kế, code, kiểm thử, bảo mật; dùng workspace/bản sao riêng, khai báo phạm vi file. Một người điều phối tích hợp lần cuối bằng patch và hash chính xác; không để nhiều luồng sửa cùng file/runtime.
3. Tái hiện lỗi với dữ liệu giả lập trước khi sửa; thêm regression test cho nguyên nhân gốc. Giữ thay đổi nhỏ, tương thích hành vi, không refactor ngoài phạm vi. Kiểm tra kết quả thật, không coi model mạnh hoặc build thành công là bằng chứng tính năng hoạt động.
4. Dùng công cụ và dependency đã pin. Trên máy làm việc cá nhân, lưu cache, tệp tạm, artifact và workspace ở ổ/thư mục được chủ máy chỉ định. Không tự cài phần mềm, đổi cấu hình hệ thống hoặc gửi mã/dữ liệu sang dịch vụ ngoài. Tránh build nặng đồng thời với tác vụ dữ liệu thật.
5. **Build frontend trước mọi lần build Go có nhúng SPA:** `cd web-next && npm ci && npm run typecheck && npm run build`, rồi từ repo root chạy `go test -mod=readonly ./...`, `go vet -mod=readonly ./...`, `go build` theo nền tảng. `main.go` nhúng `web-next/dist` và tài nguyên legacy qua `go:embed`; binary phải được build từ đúng output frontend vừa kiểm.
6. Kiểm thử phần thay đổi và regression tổng thể. Với UI, kiểm thực tế trạng thái rỗng, loading/lỗi, thao tác chính, bàn phím, màn hình rộng/hẹp, VI/EN, dark/light. Với API, phải có ca thành công, sai quyền/đăng nhập, input hỏng, giới hạn tài nguyên và ranh giới sở hữu. Upload/download/chia sẻ/migration dùng tệp/DB giả lập; đụng Telegram thật chỉ khi có phạm vi riêng được phê duyệt.
7. Review `git diff --check`, source diff và dependency/lockfile, kiểm tra bí mật trên cả staged diff và danh sách file. Chỉ stage file dự kiến bằng đường dẫn cụ thể; không `git add -A` một cách mù quáng. Commit mô tả rõ `fix(scope): ...`, `feat(scope): ...`, `test: ...`, `docs: ...`; không ghi dữ liệu riêng tư vào message. Kiểm thử thất bại thì sửa và chạy lại, không bỏ qua gate. Chỉ commit/push trong phạm vi đã được chủ repo hoặc người điều phối cho phép; sau push đọc lại commit/branch trên đúng origin.
8. Cập nhật handoff công khai bằng kết quả không nhạy cảm: commit, file/phạm vi, lệnh và test đã chạy (pass/fail/skipped), hash artifact nếu có, giới hạn và bước còn thiếu. Không ghi mật khẩu test, đường dẫn máy thật, IP/domain riêng hoặc nhật ký chứa thông tin người dùng.

## 3. Bảo mật và dữ liệu

- Không commit/publish `.env`, master key, DB/SQLite sidecar, session/cookie, bot token, API/OAuth secret, file riêng của người dùng, bản sao lưu, log, ảnh chụp có thông tin nhạy cảm, `node_modules`, binary hoặc generated dist. Lockfile và fixture hoàn toàn giả lập được phép. Kiểm tra cả artifact/release notes, không chỉ source.
- Phân tách admin, child account, khách, link chia sẻ, link chỉ nhận tệp và Vault; quyền luôn kiểm ở backend. Không lộ ID nhóm lưu trữ, host metrics hoặc cấu hình nhạy cảm qua public API/log. Không mở SSRF, truy cập file ngoài phạm vi, thực thi script từ request, hoặc tin dữ liệu bên thứ ba chưa xác minh.
- Migration phải có version/checksum ledger và giao dịch không phá hủy. Ưu tiên thêm schema, không tự xóa bản ghi trùng/thiếu tham chiếu, không đổi owner/ID Telegram, không reset mật khẩu/key hoặc tự tạo key thay cho key hỏng của DB hiện có. Bất thường cũ cần cách ly/review; giữ nguyên dữ liệu và khóa gốc.
- Không sử dụng DB thật để test. Không chạy hai service với cùng phiên Telegram. Không xóa/di chuyển/ghi đè thư mục thật hoặc dừng process không xác định. Mọi backup, restart, SSH, deploy và cutover phải có phạm vi được cấp riêng, inventory và đường quay lại đã xác minh.

## 4. Source commit ≠ release ≠ deploy

- Push lên `master` chỉ công bố mã nguồn đã review/kiểm thử. Nó **không** tự động trở thành bản cập nhật được tin cậy trên website hoặc quyền thay production.
- Release V2 chỉ theo [docs/RELEASING.md](docs/RELEASING.md): version và sequence tăng, commit bất biến, artifact Linux phù hợp, SHA-256, manifest Ed25519, tag đúng release ID, feed stable được phê duyệt. Quy trình release cũ chưa phù hợp với giao thức này; không dùng `v*` tag hoặc chạy workflow release cũ để lách gate.
- Bản checker/updater đã được thử nghiệm cô lập chưa đồng nghĩa đã tích hợp/cài đặt; khi chưa có policy, nguồn ký và adapter production đã duyệt, việc apply phải tiếp tục bị khóa. Không bật deploy theo branch push.
- V1 → V2 là migration riêng, với backup/key đầy đủ, thử trên bản sao và xác minh trước/sau; không phải bản auto-update V2.

Báo cáo bằng tiếng Việt, nêu chính xác phần đã làm/đã test và còn chặn. Không tuyên bố “không còn bug”, “đã cài” hoặc “đã deploy” nếu chưa quan sát được kết quả thực tế. Giao bản vá và bằng chứng test cho người điều phối thay vì tự ý phát hành.
