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
import { downloadUrl, streamUrl } from '@/features/files/api/filesApi'
import { escapeMediaLabel, mediaFailureText, mediaPlaybackFailure, type MediaPlaybackFailure } from '../utils/mediaPlayback'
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
let localSubtitleUrl = ""
const failure = ref<MediaPlaybackFailure | null>(null)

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
      html: escapeMediaLabel(f.filename),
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
          if (!f || player !== this) return
          releaseLocalSubtitle()
          localSubtitleUrl = URL.createObjectURL(f)
          void this.subtitle.switch(localSubtitleUrl, {
            type: ext(f.name) as Subtitle['type'],
            escape: true,
          }).catch(() => {})
          this.setting.update({ html: t('subtitles'), tooltip: escapeMediaLabel(f.name) })
        }
        input.click()
        return 'Loading...'
      }
      if (item.url) {
        releaseLocalSubtitle()
        void this.subtitle.switch(item.url as string, {
          type: item.type as Subtitle['type'],
          escape: true,
        }).catch(() => {})
        return item.html as string
      }
      releaseLocalSubtitle()
      this.subtitle.show = false
      return t('subtitles_off')
    },
  }
}

function releaseLocalSubtitle() {
  if (localSubtitleUrl) URL.revokeObjectURL(localSubtitleUrl)
  localSubtitleUrl = ''
}

function destroy() {
  player?.destroy(false)
  player = null
  releaseLocalSubtitle()
}

function init() {
  if (!container.value) return
  destroy()
  failure.value = null

  const subs = matchedSubs.value
  const e = ext(props.file.filename)
  const lang = String(locale.value)

  player = new Artplayer({
    container: container.value,
    url: streamUrl(props.file.id),
    lang: (lang === 'vi' ? 'vi' : 'en') as 'en',
    i18n: ART_I18N as never,
    type: e,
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
      escape: true,
    },
    settings: [buildSubtitleSetting()],
  })

  const active = player
  active.on('ready', () => {
    // Autoplay restrictions are not a failed recording; the user can tap Play.
    if (player === active) void active.play().catch(() => {})
  })
  active.on('video:playing', () => {
    if (player === active) failure.value = null
  })
  active.on('video:error', () => {
    if (player === active) failure.value = mediaPlaybackFailure(active.video.error)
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
  <div class="flex h-full w-full min-h-0 flex-col items-center justify-center gap-2">
    <div v-if="failure" role="alert" class="w-full shrink-0 rounded-xl bg-slate-800 p-3 text-white">
      <p class="text-sm">{{ mediaFailureText(String(locale), failure) }}</p>
      <div class="mt-2 flex flex-wrap gap-2">
        <button v-if="failure !== 'unsupported'" type="button" class="min-h-11 rounded-lg bg-white/10 px-3 text-sm" @click="init">{{ t('retry') }}</button>
        <a :href="downloadUrl(file.id)" class="inline-flex min-h-11 items-center rounded-lg bg-white/10 px-3 text-sm">{{ t('download') }}</a>
      </div>
    </div>
    <div ref="container" class="h-full min-h-0 max-h-[85vh] w-full max-w-full flex-1" />
  </div>
</template>
