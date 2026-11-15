/**
 * coloradoPath — đọc đường dẫn TƯƠNG ĐỐI của tệp khi người dùng kéo cả thư mục.
 *
 * Trình duyệt cung cấp cấu trúc qua 3 đường khác nhau:
 *   1. `<input type="file" webkitdirectory>` → `file.webkitRelativePath`
 *      = "Photos/2024/a.jpg"
 *   2. Kéo-thả → `DataTransferItem.webkitGetAsEntry()` trả FileSystemEntry có
 *      `isDirectory` / `createReader()`; đường dẫn phải tự dựng khi đi đệ quy.
 *   3. Kéo-thả không có `webkitGetAsEntry` (Firefox cũ) → `dataTransfer.files`
 *      phẳng, mất cấu trúc. Khi đó coi mọi tệp nằm ở thư mục đích.
 *
 * Không có thư viện ngoài: FileSystemEntry là API gốc của trình duyệt.
 */

/** Một tệp kèm đường dẫn tương đối tới thư mục người dùng chọn/kéo. */
export interface RelativeFile {
  file: File
  /**
   * Thư mục con tương đối, dùng "/" làm dấu phân cách.
   * "" nghĩa là tệp nằm ngay trong thư mục đích.
   */
  relDir: string
}

/** Tách "Photos/2024/a.jpg" -> { relDir: "Photos/2024" }. */
function dirOf(relativePath: string): string {
  const cleaned = relativePath.replace(/\\/g, '/').replace(/^\/+/, '')
  const idx = cleaned.lastIndexOf('/')
  return idx === -1 ? '' : cleaned.slice(0, idx)
}

/**
 * Từ danh sách File của `<input webkitdirectory>` hoặc của một lần kéo-thả mà
 * trình duyệt đã điền sẵn `webkitRelativePath`.
 */
export function fromFileList(files: File[] | FileList): RelativeFile[] {
  const out: RelativeFile[] = []
  for (const f of Array.from(files)) {
    const rel = (f as File & { webkitRelativePath?: string }).webkitRelativePath || ''
    out.push({ file: f, relDir: dirOf(rel) })
  }
  return out
}

/** Đọc toàn bộ entry trong một thư mục (readEntries trả về theo lô ~100). */
function readAllEntries(reader: FileSystemDirectoryReader): Promise<FileSystemEntry[]> {
  return new Promise((resolve, reject) => {
    const acc: FileSystemEntry[] = []
    const step = () => {
      reader.readEntries((batch) => {
        if (batch.length === 0) {
          resolve(acc)
          return
        }
        acc.push(...batch)
        step()
      }, reject)
    }
    step()
  })
}

function entryToFile(entry: FileSystemFileEntry): Promise<File> {
  return new Promise((resolve, reject) => entry.file(resolve, reject))
}

/** Đi đệ quy một entry, dồn mọi tệp kèm thư mục tương đối. */
async function walkEntry(entry: FileSystemEntry, relDir: string, out: RelativeFile[]): Promise<void> {
  if (entry.isFile) {
    try {
      const file = await entryToFile(entry as FileSystemFileEntry)
      out.push({ file, relDir })
    } catch {
      // Một tệp lỗi (bị xoá/không đọc được) không được làm hỏng cả lần kéo.
    }
    return
  }
  if (entry.isDirectory) {
    const dir = entry as FileSystemDirectoryEntry
    const entries = await readAllEntries(dir.createReader())
    const sub = relDir ? `${relDir}/${entry.name}` : entry.name
    for (const e of entries) {
      await walkEntry(e, sub, out)
    }
  }
}

/**
 * Kéo-thả: dựng lại cấu trúc thư mục từ DataTransfer.
 * Trả null khi trình duyệt không hỗ trợ webkitGetAsEntry — caller nên quay về
 * `fromFileList(dataTransfer.files)`.
 */
export async function fromDataTransfer(dt: DataTransfer): Promise<RelativeFile[] | null> {
  const items = Array.from(dt.items || [])
  const canWalk = items.some((it) => typeof it.webkitGetAsEntry === 'function')
  if (!canWalk) return null

  const out: RelativeFile[] = []
  for (const item of items) {
    if (item.kind !== 'file') continue
    const entry = item.webkitGetAsEntry()
    if (!entry) continue
    // Entry ở cấp gốc: tên thư mục gốc KHÔNG được đưa vào relDir, vì người dùng
    // đang ở trong thư mục đích — kéo "Photos" vào /Files phải tạo /Files/Photos.
    if (entry.isDirectory) {
      const entries = await readAllEntries((entry as FileSystemDirectoryEntry).createReader())
      for (const e of entries) {
        await walkEntry(e, entry.name, out)
      }
    } else {
      await walkEntry(entry, '', out)
    }
  }
  return out
}

/**
 * Danh sách thư mục cần tạo, sắp theo ĐỘ SÂU tăng dần.
 * Cha phải tồn tại trước con, nếu không lần tạo con sẽ báo lỗi folder not found.
 */
export function dirsToCreate(entries: RelativeFile[]): string[] {
  const set = new Set<string>()
  for (const e of entries) {
    if (!e.relDir) continue
    const parts = e.relDir.split('/')
    let acc = ''
    for (const p of parts) {
      acc = acc ? `${acc}/${p}` : p
      set.add(acc)
    }
  }
  return [...set].sort((a, b) => {
    const da = a.split('/').length
    const db = b.split('/').length
    return da === db ? a.localeCompare(b) : da - db
  })
}
