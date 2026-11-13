<script setup lang="ts">
/**
 * VideoPlayer — ArtPlayer với đầy đủ tính năng như v1:
 * tốc độ phát, tỉ lệ khung hình, PiP, tua nhanh, khoá, airplay,
 * và tự động ghép phụ đề (.srt/.vtt/.ass) cùng thư mục.
 */
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import Artplayer from 'artplayer'
import type { Setting, SettingOption, Subtitle } from 'artplayer'
import { streamUrl } from '@/features/files/api/filesApi'
import type { FileItem } from '@/shared/types'

const props = defineProps<{
  file: FileItem
  /** Danh sách file cùng thư mục — dùng để prev/next. */
  fileList?: FileItem[]
  /**
   * Danh sách đầy đủ cùng thư mục (gồm cả file không preview được như .srt)
   * — dùng để tìm phụ đề đi kèm. Mặc định fallback về fileList.
   */
  subtitleList?: FileItem[]
}>()

const { t, locale } = useI18n()
const container = ref<HTMLDivElement | null>(null)
let player: Artplayer | null = null

const SUB_EXT = ['srt', 'vtt', 'ass']

function ext(name: string): string {
  const i = name.lastIndexOf('.')
  return i === -1 ? '' : name.slice(i + 1).toLowerCase()
}

function base(name: string): string {
  const i = name.lastIndexOf('.')
  return (i === -1 ? name : name.slice(0, i)).toLowerCase()
}

/**
 * Tìm phụ đề khớp tên video trong cùng thư mục.
 * Khớp chính xác base, hoặc base + "." (vd: "phim.srt", "phim.vi.srt").
 * Giữ nguyên logic của v1 findSubtitlesForVideo.
 */
const matchedSubs = computed(() => {
  const list = props.subtitleList ?? props.fileList ?? []
  const videoBase = base(props.file.filename)
  if (!videoBase) return []

  return list
    .filter((f) => {
      if (f.is_folder) return false
      const e = ext(f.filename)
      if (!SUB_EXT.includes(e)) return false
      const sb = base(f.filename)
      return sb === videoBase || sb.startsWith(videoBase + '.')
    })
    .map((f) => ({
      html: f.filename,
      url: streamUrl(f.id),
      type: ext(f.filename),
    }))
})

/** Bản dịch ArtPlayer (giữ theo v1). */
const ART_I18N: Record<string, Record<string, string>> = {
  vi: {
    Play: 'Phát',
    Pause: 'Tạm dừng',
    'Play Speed': 'Tốc độ phát',
    'Playback Rate': 'Tốc độ phát',
    'Aspect Ratio': 'Tỉ lệ khung hình',
    Normal: 'Bình thường',
    Flip: 'Lật video',
    Horizontal: 'Xoay ngang',
    Vertical: 'Xoay dọc',
    Fullscreen: 'Toàn màn hình',
    'Web Fullscreen': 'Toàn màn hình Web',
    'Mini Player': 'Trình phát thu nhỏ',
    PIP: 'Ảnh trong ảnh',
    'PIP Mode': 'Ảnh trong ảnh',
    Pip: 'Ảnh trong ảnh',
    'Pip Mode': 'Ảnh trong ảnh',
    'Enter PIP': 'Bật Ảnh trong ảnh',
    'Exit PIP': 'Tắt Ảnh trong ảnh',
    Volume: 'Âm lượng',
    Mute: 'Tắt tiếng',
    Reconnect: 'Kết nối lại',
    Screenshot: 'Chụp màn hình',
    Subtitle: 'Phụ đề',
    'Video info': 'Thông tin video',
    Close: 'Đóng',
    Setting: 'Cài đặt',
    Settings: 'Cài đặt',
    'Show setting': 'Cài đặt',
    'Show Setting': 'Cài đặt',
  },
}

/** Menu chọn phụ đề + nạp phụ đề từ máy. */
function buildSubtitleSetting(): Setting {
  const subs = matchedSubs.value
  const selector: Setting[] = [
    { html: t('subtitles_off'), default: subs.length === 0 },
  ]
  subs.forEach((s, i) => {
    selector.push({ html: s.html, url: s.url, type: s.type, default: i === 0 })
  })
  selector.push({ html: t('subtitles_local'), isLocal: true })

  return {
    width: 250,
    html: t('subtitles'),
    tooltip: subs.length > 0 ? subs[0]!.html : t('subtitles_off'),
    selector,
    onSelect(this: Artplayer, item: SettingOption) {
      if (item.isLocal) {
        const input = document.createElement('input')
        input.type = 'file'
        input.accept = '.vtt,.srt,.ass'
        input.onchange = (e) => {
          const f = (e.target as HTMLInputElement).files?.[0]
          if (!f) return
          const url = URL.createObjectURL(f)
          this.subtitle.switch(url, {
            type: ext(f.name) as Subtitle['type'],
            escape: false,
          })
          this.setting.update({ html: t('subtitles'), tooltip: f.name })
        }
        input.click()
        return 'Loading...'
      }
      if (item.url) {
        this.subtitle.switch(item.url as string, {
          type: item.type as Subtitle['type'],
          escape: false,
        })
        return item.html as string
      }
      this.subtitle.show = false
      return t('subtitles_off')
    },
  }
}

function destroy() {
  player?.destroy(false)
  player = null
}

function init() {
  if (!container.value) return
  destroy()

  const subs = matchedSubs.value
  const e = ext(props.file.filename)
  const lang = String(locale.value)

  player = new Artplayer({
    container: container.value,
    url: streamUrl(props.file.id),
    lang: (lang === 'vi' ? 'vi' : 'en') as 'en',
    i18n: ART_I18N as never,
    type: e === 'mkv' ? 'mp4' : e,
    autoplay: true,
    fullscreen: true,
    fullscreenWeb: true,
    pip: true,
    setting: true,
    playbackRate: true,
    aspectRatio: true,
    autoMini: true,
    playsInline: true,
    lock: true,
    fastForward: true,
    airplay: true,
    autoSize: false,
    theme: '#6366f1',
    moreVideoAttr: {
      playsInline: true,
    },
    subtitle: {
      url: subs.length > 0 ? subs[0]!.url : '',
      type: (subs.length > 0 ? subs[0]!.type : 'vtt') as Subtitle['type'],
      style: {
        color: '#ffffff',
        fontSize: '20px',
        textShadow: '0 0 4px #000, 0 0 4px #000',
      },
      escape: false,
    },
    settings: [buildSubtitleSetting()],
  })

  player.on('ready', () => {
    void player?.play()
  })
}

onMounted(init)
onBeforeUnmount(destroy)

// Đổi video (prev/next trong FilePreviewModal) → dựng lại player.
watch(
  () => props.file.id,
  () => init(),
)
watch(locale, () => init())
</script>

<template>
  <div class="flex h-full w-full items-center justify-center">
    <div ref="container" class="h-full max-h-[85vh] w-full max-w-full" />
  </div>
</template>
