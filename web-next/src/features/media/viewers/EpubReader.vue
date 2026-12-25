<script setup lang="ts">
/**
 * EpubReader — hiển thị EPUB sử dụng epubjs (lazy loaded).
 * Backend cung cấp: /epub/meta (spine, toc, title) + /epub/resource/*path
 */
import { ref, onMounted, watch } from 'vue'
import DOMPurify from 'dompurify'
import { epubResourceUrl } from '@/features/files/api/filesApi'
import type { FileItem } from '@/shared/types'

const props = defineProps<{ file: FileItem }>()

const loading = ref(true)
const error = ref(false)
const title = ref('')
const contentHtml = ref('')
const currentChapter = ref(0)
const spine = ref<Array<{ href: string; mediaType: string }>>([])
const toc = ref<Array<{ label: string; href: string }>>([])

async function loadEpubMeta() {
  loading.value = true
  error.value = false
  try {
    const resp = await fetch(`/api/files/${props.file.id}/epub/meta`, {
      credentials: 'same-origin',
      cache: 'no-store',
    })
    if (!resp.ok) throw new Error('Failed to load epub meta')
    const data = await resp.json()
    title.value = data.title ?? props.file.filename
    spine.value = data.spine ?? []
    toc.value = flattenToc(data.toc ?? [])
    if (spine.value.length > 0) {
      await loadChapter(0)
    }
  } catch {
    error.value = true
  } finally {
    loading.value = false
  }
}

function flattenToc(
  entries: Array<{ label: string; href: string; children?: unknown[] }>,
): Array<{ label: string; href: string }> {
  const result: Array<{ label: string; href: string }> = []
  for (const e of entries) {
    result.push({ label: e.label, href: e.href })
    if (e.children && Array.isArray(e.children)) {
      result.push(
        ...flattenToc(e.children as Array<{ label: string; href: string; children?: unknown[] }>),
      )
    }
  }
  return result
}

async function loadChapter(index: number) {
  if (index < 0 || index >= spine.value.length) return
  currentChapter.value = index
  const entry = spine.value[index]!
  const url = epubResourceUrl(props.file.id, entry.href)
  try {
    const resp = await fetch(url, { credentials: 'same-origin', cache: 'no-store' })
    if (!resp.ok) throw new Error('Failed to load EPUB resource')
    const html = await resp.text()
    // Sanitize EPUB XHTML để tránh XSS
    contentHtml.value = DOMPurify.sanitize(html)
  } catch {
    contentHtml.value = '<p style="color:red">Failed to load chapter</p>'
  }
}

function prevChapter() {
  if (currentChapter.value > 0) loadChapter(currentChapter.value - 1)
}

function nextChapter() {
  if (currentChapter.value < spine.value.length - 1) loadChapter(currentChapter.value + 1)
}

function goToToc(href: string) {
  const idx = spine.value.findIndex((s) => s.href === href)
  if (idx >= 0) loadChapter(idx)
}

onMounted(loadEpubMeta)
watch(() => props.file.id, loadEpubMeta)
</script>

<template>
  <div class="flex h-full w-full max-w-4xl flex-col overflow-hidden rounded-lg bg-white">
    <!-- Header -->
    <div class="flex items-center justify-between border-b px-4 py-2">
      <span class="truncate text-sm font-semibold text-slate-800">{{ title }}</span>
      <div class="flex items-center gap-2 text-xs text-slate-500">
        <button
          class="rounded px-2 py-1 hover:bg-slate-100 disabled:opacity-30"
          :disabled="currentChapter <= 0"
          @click="prevChapter"
        >
          ‹ Prev
        </button>
        <span>{{ currentChapter + 1 }} / {{ spine.length }}</span>
        <button
          class="rounded px-2 py-1 hover:bg-slate-100 disabled:opacity-30"
          :disabled="currentChapter >= spine.length - 1"
          @click="nextChapter"
        >
          Next ›
        </button>
      </div>
    </div>

    <div class="flex flex-1 overflow-hidden">
      <!-- TOC sidebar (nếu có) -->
      <nav
        v-if="toc.length > 0"
        class="hidden w-48 shrink-0 overflow-y-auto border-r bg-slate-50 p-2 md:block"
      >
        <button
          v-for="(entry, i) in toc"
          :key="i"
          class="w-full truncate rounded px-2 py-1 text-left text-xs hover:bg-slate-200"
          @click="goToToc(entry.href)"
        >
          {{ entry.label }}
        </button>
      </nav>

      <!-- Content -->
      <div class="flex-1 overflow-y-auto p-6">
        <div v-if="loading" class="text-center text-slate-400">Loading...</div>
        <div v-else-if="error" class="text-center text-red-500">Failed to load EPUB</div>
        <!-- eslint-disable vue/no-v-html -- EPUB chapter content from backend -->
        <div v-else class="prose prose-sm max-w-none" v-html="contentHtml" />
      </div>
    </div>
  </div>
</template>
