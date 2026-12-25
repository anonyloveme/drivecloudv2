# DriveCloud V2 — quy trình phát hành và cập nhật có chữ ký

**Tiêu chuẩn nguồn và giao thức publisher/checker. Không phải hướng dẫn chạy deploy ngay.**
Source repository: `anonyloveme/drivecloudv2` (public `master`). A source commit, an approved signed release, and an installed release are three separate states.

## 1. Trạng thái hiện tại và giới hạn

Baseline nguồn công khai `b736ebecb449d4d801639bb108a54de230b6750b`; bản sửa quyền riêng tư API/setup tiếp theo đã được push tại `d5a43bf775d8e7c12327c2fde462a1e60b877a8f`. Dùng HEAD mới nhất đã review khi chuẩn bị release; cả hai mốc trên là source commit, không phải signed release. Trình checker và supervisor V2 đã có ứng viên riêng, được kiểm thử cô lập, **chưa xác nhận cài đặt/provision production hoặc tích hợp apply vào website/CLI** tại mốc chuẩn hóa này. Các đường dẫn `updater/manifest.go`, `updater/network.go`, `updater/ledger.go`, `updater/dryrun.go`, `updater/supervisor*.go`, `cmd/drivecloud-update/` và API/UI updater bên dưới mô tả đúng contract của ứng viên, không khẳng định đã có trên master. Khi merge, đối chiếu lại các verifier.

- Checker chỉ xác minh thông tin release đã ký, không tải binary, thực thi lệnh, migrate, restart hay apply. Website/CLI apply đang bị khóa.
- Supervisor cô lập đã thử giao dịch **cùng schema** trên DB/file/service fixture. Chưa có production service adapter, writer-admission toàn diện, IPC/listener được provision, signing/publishing production hay Linux crash/recovery proof. Không nối prototype với live DB/TG.
- V1 → V2 là quy trình migration/acceptance riêng và phải hoàn tất trước khi bootstrap updater V2. Không tự nhận một bản V1, tag cũ hoặc binary có version kế thừa là installed V2 identity.
- Đây không phải đầy đủ TUF: thiếu delegated roles, threshold/key rotation/revocation, timestamp/snapshot separation và quy trình phục hồi ký. Không hạ mức trust để phát hành.

### Workflow hiện có chưa đạt chuẩn

`.github/workflows/release.yml` hiện kích hoạt theo nhánh `main`, tag `v*` và manual dispatch; bước GoReleaser dùng `--skip=validate`, không có gate test/signing/feed V2 đầy đủ; `.goreleaser.yaml` còn trỏ repo upstream khác, tạo tar.gz/zip thay vì raw ELF. Docker workflow phát hành image riêng khi có tag. `.github/workflows/wiki-sync.yml` cũng là workflow legacy cho `main`. Các workflow này **không phải** publisher V2 được duyệt. Cần review riêng việc truyền default API credentials vào build; tuyệt đối không nhúng credentials riêng tư của production vào artifact public. Không push tag `v*`, không chạy workflow legacy, không đổi tag của manifest để làm vừa workflow cũ. Chưa bật auto-deploy từ `master`.

## 2. Gate nguồn → build

1. Xác minh origin/repo/branch, working tree sạch theo phạm vi dự kiến, commit SHA đầy đủ, review code/permission/security và các dependency/lockfile. Không force-push, không bỏ qua kiểm tra để tạo tag.
2. Go version theo `go.mod` (baseline dùng Go 1.26.2), Node theo workflow V2 hiện tại (Node 24), npm theo lockfile. Ghi phiên bản thực tế và build flags. Dependency fetch phải được phép; ưu tiên cache đã xác minh/pin. Không chạy `go mod tidy` tự động trong release rồi âm thầm đổi source; dùng `-mod=readonly`.
3. Trong checkout đã xác minh, build frontend **trước** khi test/build package Go nhúng SPA. `web-next/dist` không được tái sử dụng từ commit khác. Giữ các template/static legacy cần embed. Các lệnh chuẩn (chạy trong workspace riêng, không production):

```sh
# From the approved clean source checkout.
git status --short
git rev-parse HEAD
git diff --check
(cd web-next && npm ci && npm run typecheck && npm run build)
go test -mod=readonly ./... -count=1
go vet -mod=readonly ./...
```

4. Regression bắt buộc theo phạm vi: admin/session & child/cross-owner access, public share/download & upload-only request, SSRF/URL/ZIP/path traversal/resource limits, storage integrity/error/cancel/retry, không lộ secret/log/group ID, migration có dữ liệu cũ/khóa đúng/sai/mất, backup/restore và trạng thái offline. UI: Vietnamese/English, desktop/mobile, bàn phím, dark/light, trạng thái rỗng/loading/lỗi, button thật sự bấm được. Test thật dùng fixture chỉ của QA; ghi rõ phần chưa chạy và mọi network/TG test được phê duyệt riêng.
5. Build artifact sau khi các gate qua. Chọn `VERSION` đúng chuẩn mục 3, `COMMIT` là SHA đã review, `BUILD_DATE` UTC. `ARTIFACT_DIR` là thư mục artifact riêng đã được cấp quyền (tồn tại, không phải live data). Ví dụ lệnh cross-build Linux:

```sh
# Set VERSION, COMMIT, BUILD_DATE, ARTIFACT_DIR to the approved candidate first.
set -eu
test "$(git rev-parse HEAD)" = "$COMMIT"
test -n "$VERSION" && test -n "$COMMIT" && test -n "$BUILD_DATE" && test -d "$ARTIFACT_DIR"
CGO_ENABLED=0 GOOS=linux GOARCH=arm64 GOARM64=v8.0 \
  go build -mod=readonly -trimpath -buildvcs=false \
  -ldflags "-s -w -X main.version=$VERSION -X main.commit=$COMMIT -X main.date=$BUILD_DATE" \
  -o "$ARTIFACT_DIR/drivecloud-v2-linux-arm64" .

CGO_ENABLED=0 GOOS=linux GOARCH=amd64 GOAMD64=v1 \
  go build -mod=readonly -trimpath -buildvcs=false \
  -ldflags "-s -w -X main.version=$VERSION -X main.commit=$COMMIT -X main.date=$BUILD_DATE" \
  -o "$ARTIFACT_DIR/drivecloud-v2-linux-amd64" .
```

Xác minh artifact đã build (ví dụ Linux, không cài thêm công cụ chỉ để chạy các lệnh này):

```sh
sha256sum "$ARTIFACT_DIR/drivecloud-v2-linux-arm64"
wc -c < "$ARTIFACT_DIR/drivecloud-v2-linux-arm64"
readelf -h "$ARTIFACT_DIR/drivecloud-v2-linux-arm64"
go version -m "$ARTIFACT_DIR/drivecloud-v2-linux-arm64"
```

Trên Windows có thể dùng Get-FileHash -Algorithm SHA256 và độ dài file; chuẩn hóa digest lowercase. Chỉ chạy binary --version và smoke test trong staging Linux đúng kiến trúc để xác nhận metadata đã link; không thực thi trực tiếp ở môi trường build khác arch.
ARM64 là target Linux ưu tiên; chỉ quảng bá amd64 nếu được kiểm riêng. Cross-compile chỉ cho biết binary build được. Kiểm tra ELF/architecture, metadata commit/version, exact byte length, SHA-256 và frontend embedded; chạy acceptance trên đúng OS/arch (ít nhất Linux ARM64) trong staging riêng. Không coi cross-build là native runtime test. Không nhúng thông tin xác thực, khóa ký, mặc định API riêng tư, bot/OAuth secret hoặc môi trường production vào binary/ảnh container. Không lưu generated dist, binary, DB hoặc cache vào source commit.

## 3. Phiên bản, tag, channel

| Thành phần | Contract chính xác |
|---|---|
| Product | `drivecloud-v2` |
| Repository | Lowercase `owner/repository` theo local trusted policy; owner 1–39 ký tự chữ/số ASCII hoặc dấu `-`, tên repo 1–100 ký tự chữ/số ASCII hoặc `-_.`, đều bắt đầu chữ/số; không `..`, hậu tố `.` hoặc `.git` (mục tiêu công khai của dự án: `anonyloveme/drivecloudv2`, chưa tự động provision) |
| Channel | Chỉ `stable` |
| Version | Canonical `2.X.Y`; X/Y là 0 hoặc số nguyên không zero đầu, tối đa 6 chữ số mỗi phần. Không `v`, prerelease hay build suffix. Không dùng version kế thừa của app làm V2 identity nếu chưa bind trusted policy. |
| Sequence | Số nguyên 1..9007199254740991; tăng nghiêm ngặt cho release mới cùng với version. |
| Release ID / GitHub tag | Chính xác `drivecloud-v2-<sequence>-<version>`; tag trỏ đúng commit đã ký trong manifest. **Không** dùng `v2.X.Y` thay thế. |
| Commit | SHA Git 40 hex lowercase, không toàn 0, chính xác source đã build và review. |

Version theo SemVer trong major 2 (fix → patch, feature tương thích → minor). Major mới, prerelease/beta/channel khác hoặc đổi giao thức cần review trước; checker hiện tại từ chối. Không thay bytes, ghi chú, ngày hiệu lực, artifact hay metadata của cùng một sequence đã ký/quan sát. Nếu cần sửa release đã phát hành, tạo version/sequence cao hơn, test lại và ký mới; không retag, force-push hoặc reset anti-rollback floor.

## 4. Manifest và chữ ký (wire format của ứng viên)

**Phải tạo bằng struct cố định và `json.Marshal` như verifier, không tự format JSON bằng editor/jq.** Canonical compact UTF-8, đúng thứ tự tất cả field như dưới; không thêm field, duplicate, BOM, whitespace/reorder hay newline cuối. Giới hạn manifest 48 KiB, envelope 96 KiB.

Fields của `Manifest` **theo thứ tự**:

| Field | Kiểu và điều kiện |
|---|---|
| `product` | string, `drivecloud-v2` |
| `repository` | string, chính xác policy repo lowercase hợp lệ |
| `channel` | string, `stable` |
| `sequence` | uint64 JS-safe, mục 3 |
| `release_id` | string, công thức mục 3 |
| `version` | string, exact canonical V2 |
| `commit` | string, exact Git SHA |
| `issued_unix` | int64, UTC Unix seconds dương; không quá 5 phút tương lai so với checker |
| `expires_unix` | int64, lớn hơn issued, hiệu lực tối đa 7 ngày; phải còn hạn |
| `minimum_sequence` | uint64 dương ≤ sequence; installed sequence phải ≥ giá trị này để compatible |
| `from_schema` | uint64 dương JS-safe, schema installed phải bằng giá trị này |
| `to_schema` | uint64 dương JS-safe ≥ from_schema |
| `migration_sha256` | string, rỗng nếu from_schema == to_schema, nếu khác thì SHA-256 lowercase 64 hex không toàn 0 của migration đã duyệt |
| `backward_compatible` | bool đã review theo bằng chứng; là metadata có ký, **không** chứng minh rollback an toàn hay mở apply |
| `artifacts` | array 1–2 artifact, một record mỗi architecture |
| `notes` | array tối đa 12 mục text, mỗi mục ≤512 byte UTF-8, không control/format characters, không HTML hoặc thông tin riêng tư |

Fields mỗi `Artifact` **theo thứ tự**: `os` (string `linux`), `arch` (string `arm64` hoặc `amd64`), `name` (string đúng `drivecloud-v2-linux-arm64` hoặc `drivecloud-v2-linux-amd64` tương ứng), `bytes` (int64, 64..268435456), `sha256` (64 ký tự hex lowercase, không toàn 0). Artifact là **raw ELF64 little-endian** ET_EXEC/ET_DYN với machine phù hợp (ARM64=183, AMD64=62), đúng length và SHA-256. Không nén zip/tar.gz, không URL trong manifest, không Windows/Docker image trong feed hiện tại. SHA kiểm tra toàn bộ raw artifact, không chỉ header; định danh không phải bằng chứng binary an toàn.

Ký Ed25519 detached trên **chính xác** message:

```text
ASCII "DriveCloud-V2-update-manifest-v1" || NUL (0x00) || canonical_manifest_bytes
```

`Envelope` theo đúng thứ tự hai string: `manifest_b64`, `signature_b64`. Cả hai dùng **standard strict base64 có padding chuẩn** (`base64.StdEncoding`, không Raw/URL variant); chữ ký decode đúng 64 byte. Ví dụ logic publisher khi verifier đã được review/merge:

```go
// Reference only; not a signing tool or a release workflow.
manifestBytes, err := json.Marshal(manifest) // updater.Manifest
// Check err, field policy, exact artifact proofs and approvals before signing.
signature := ed25519.Sign(externalSigningKey, updater.SigningMessage(manifestBytes))
envelopeBytes, err := json.Marshal(updater.Envelope{
    ManifestB64: base64.StdEncoding.EncodeToString(manifestBytes),
    SignatureB64: base64.StdEncoding.EncodeToString(signature),
})
// Check err; write exact envelope bytes, no final newline, in the release workspace.
```

Manifest digest cho policy/ledger/approval là SHA-256 của **raw decoded canonical manifest bytes**, không phải SHA của envelope, artifact hoặc zip. Verifier dùng `CanonicalDecode`, `VerifyEnvelope`, `VerifyArtifact/VerifyArtifactFile` để đối chiếu signature/struct/rollback floor/expiry/architecture/exact bytes. Policy public key Ed25519 là 32 byte nonzero, canonical standard base64, được provision độc lập từ nguồn tin cậy. **Private signing key phải ở ngoài repo, build, runtime web, DB, release và log** (isolated/offline signer hoặc hardware vault được phê duyệt). Không lấy key tin cậy từ release/feed, không dùng key demo/fixture, không để subagent tự sinh một trust root để lách verification. Rotation/revocation cần protocol được review riêng.

## 5. GitHub Releases và stable feed

Checker không đọc “latest release”, commit history hay arbitrary GitHub API result làm nguồn tin cậy. Cấu hình policy ràng buộc repo, channel, public key và arch. Hai địa chỉ cố định thực tế của ứng viên:

- Metadata check: `https://raw.githubusercontent.com/<owner>/<repository>/refs/heads/drivecloud-v2-stable/update-envelope.json`.
- Asset (supervisor candidate): `https://github.com/<owner>/<repository>/releases/download/<release_id>/<artifact_name>`.

Chỉ metadata GET khi admin chủ động check và policy hợp lệ: HTTPS, fixed host, public DNS pin tại connect, TLS verified, không proxy/redirect/cookie/token, bounded bytes/time. Supervisor asset tải từ URL dựng sẵn sau verification, một redirect HTTPS tối đa tới `release-assets.githubusercontent.com` với prefix path `/github-production-release-asset-`; không chuyển credentials, không ghi signed CDN query vào log; không second redirect/private host/archives/scripts. Asset xác minh lại exact length, SHA, ELF trước khi sử dụng. Public repo mới tương thích checker này; private repo/token flow chưa hỗ trợ.

Phát hành chỉ sau phê duyệt riêng:

1. Source commit chính xác đã review, test và được push. Đăng ký release identity/sequence/version, không tái sử dụng sequence/tag cũ; tạo artifacts đã kiểm theo mục 2.
2. Dựng manifest từ exact bytes, xác thực policy/compatibility/fixture và ký bằng signer độc lập. Kiểm thử signature valid/invalid, altered manifest/asset, expired, wrong arch/hash/size, downgrade/equivocation, malformed JSON, missing feed. Ghi receipt nguồn và artifact; không đưa dữ liệu riêng tư vào ghi chú.
3. Sau khi có quyền tạo release, tag chính xác bằng `release_id` trên đúng commit; tạo GitHub Release với **đúng raw asset names** đã ký. Không dùng GoReleaser workflow legacy. Có thể kèm checksum/SBOM/release notes để người kiểm tra, nhưng các tệp đó không thay cho signed manifest.
4. Đọc lại tag/commit và tải/kiểm chứng asset công khai bằng URL cố định, exact bytes/hash/arch, test staging bản chính xác. Nếu bất kỳ asset hoặc identity nào sai, không cập nhật feed.
5. **Publish feed sau cùng:** nhánh `drivecloud-v2-stable` chứa file `update-envelope.json` phải là exact signed envelope, không format lại/force-push. Mọi thay đổi feed là hành động release có quyền riêng. Checker dùng policy đã provision tin cậy để đọc; production phải có gate kiểm riêng trước khi bật.
6. Metadata quá hạn → trạng thái expired/check required; giữ floor. Không “refresh” cùng sequence bằng expires mới (equivocation). Timestamp/refresh protocol tách biệt là việc cần thiết kế thêm, không giả vờ cùng sequence là hợp lệ.

## 6. Provisioning và hành vi checker

Chỉ sau V1→V2 migration thành công, đã xác minh installed release thật và independently trusted key. `DRIVECLOUD_UPDATE_POLICY` rỗng/không hợp lệ → disabled; online trusted mode hỗ trợ Linux đúng architecture. Policy root-owned regular file, absolute path, ancestry không symlink/ghi group-world, ordered JSON fields:

`repository`, `channel`, `public_key`, `installed_sequence`, `installed_manifest_sha256`, `installed_version`, `installed_commit`, `installed_schema`, `architecture`, `ui_origin`, `state_dir`.

`ui_origin` exact HTTPS origin, không path/query/fragment; `state_dir` private absolute non-root directory. Policy không do browser cung cấp. State checker dùng thư mục service-user private (khuyến nghị 0700) và regular single-link `ledger.json` (khuyến nghị 0600); ancestry được xác minh. Ledger canonical fields theo thứ tự: `format`=1, `policy_id`=SHA-256 của canonical JSON 4-string array [repository,channel,public_key,architecture], `highest_sequence`, `highest_version`, `manifest_sha256`, `observed_unix`=0 lúc bootstrap, `envelope`=null lúc bootstrap. Chỉ bootstrap từ installed identity đã xác minh; không tin web state làm apply authority. Không chữa ledger bằng reset, không tự xóa stale lock.

API ứng viên: `GET /api/update/status`, `POST /api/update/check`, `POST /api/update/apply` (disabled). Yêu cầu session cookie admin thực sự còn hạn, không Basic/Bearer/API key/child. POST yêu cầu CSRF và exact operator-approved Origin, không nhận URL/repo/path/query/body từ client. Check chỉ đọc metadata, cập nhật observation ledger và audit đã lược bỏ nhạy cảm (khi hợp lệ), không deploy. CLI `drivecloud-update status --policy <absolute-policy-file>` hoặc `check --policy <absolute-policy-file>` chỉ đọc cached state; `check --online --policy <absolute-policy-file>` mới dùng mạng. CLI yêu cầu đường dẫn policy tuyệt đối rõ ràng; không suy ra từ cấu hình web. `dry-run --simulate --staging-root ... --policy ... --envelope ... --artifact ... --scenario ...` chỉ chứng minh envelope/ELF trên fixture và mô phỏng gate, không chạy binary, không thay DB hoặc service. `apply --channel stable` luôn bị từ chối trong CLI hiện tại.

## 7. Gate apply/rollback và migration

**Production apply còn bị khóa cho đến khi supervisor/adapter được review, kiểm thực tế Linux và phê duyệt.** Prototype supervisor chỉ same-schema, `migration_sha256=""` (schema-changing cần thiết kế/test riêng), có ledger độc lập root và approvals một lần bound release/manifest/artifact & admin session/password. Dự kiến gate bắt buộc:

- Xác minh chính xác installed identity/current schema, remaining disk, file/key/DB/persistent paths, exact V2 service, admin reauth và signed candidate. Reject unsigned/downgrade/incompatible, hết hạn, sai arch, journal/lock bất thường. Không shell/sudo/systemctl từ web, không chạy downloaded ELF dưới root.
- Staging riêng, immutable artifact; đóng admission tất cả writer (upload/rename/API/WebDAV/S3/Vault/Google/background/backup), drain và xác minh zero active writes/jobs; defer nếu chưa drain. Không hủy hoặc giết tác vụ khác theo wildcard.
- Consistent SQLite snapshot (SQLite backup hoặc `VACUUM INTO` đã review, không copy raw DB đang WAL) + exact key/config/session và toàn bộ persistent state cần thiết. Verify integrity/FK/full original metadata hoặc hợp đồng compatibility, hash và quyền owner. Giữ V1/live/old release nguyên; không tự xóa stale task hoặc mất tham chiếu.
- Prototype swap atomic regular `current.json` identity pointer, không tự chạy lệnh hoặc service. Adapter tương lai phải cố định service V2-only, readback exact identity và journal/audit durable. Khởi động bản mới **read-only**, hai lần health độc lập cách nhau và kiểm version/commit/schema/DB/key/assets/Telegram-ready/no Setup, zero jobs, admission closed.
- Nếu thất bại **trước** khi mở writes và đã chứng minh chưa có writes mới, chỉ rollback qua snapshot + old exact release đã xác minh, health lại old read-only rồi mới mở admission. Nếu restore/journal/health không chắc chắn, giữ closed và chuyển manual recovery. Giữ snapshot, old/new artifacts.
- Persist `write_admission_pending` **trước** khi mở writes. Sau khi write mới có thể đã được nhận (kể cả kết quả không chắc chắn), tuyệt đối không restore DB cũ/auto rollback; manual reconciliation/forward fix với release mới được đánh giá. Không hạ anti-rollback floor sau rollback service. Khóa stale/journal incomplete cần review, không tự xóa.
- Không tự setup signing key hoặc cập nhật production từ `master`, không apply schema mới chưa có compatibility test trên bản sao. V1→V2 dùng CLI `migration-offline` trên protected consistent copy; `--confirm-offline-copy`, `--snapshot`, `--key-file`, tùy chọn `--rehearse-into` thư mục mới. Lệnh này chỉ preflight/rehearse; không dùng live path, không tự cutover, không chạy V1/V2 song song dùng cùng phiên Telegram.

## 8. Cổng duyệt CI/publisher trong tương lai

Chỉ triển khai sau một đợt review riêng. CI mặc định build/test/lint/vet/security/compatibility với quyền read-only, không ký/publish/deploy và không secrets production. Release workflow mới cần manual approved release identity, protected branch/tag/environment, action pin bằng commit SHA, quyền tối thiểu, dependency lock, provenance checks, exact artifact upload/read-back và signer độc lập. Feed publish là bước phê duyệt cuối sau tất cả gate; không tự động do branch push, không dùng `--skip=validate`.

Release receipt lưu source commit, version/sequence/release ID, OS/arch, test evidence (native vs cross-build), exact artifact bytes/SHA, canonical manifest SHA, kiểm chữ ký, tag/asset verify và approved feed commit. Không lưu secret, live DB/user data, session/key, host/path riêng, token hoặc log thô trong repo/release assets/notes. Chỉ tuyên bố “available” khi signed metadata được checker xác minh; “installed” khi có acceptance thực tế sau apply, không dựa vào GitHub status.
