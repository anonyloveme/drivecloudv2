<script setup lang="ts">
import { computed,onMounted,ref } from 'vue'
import {useI18n} from 'vue-i18n'
const {locale}=useI18n()
const vi=computed(()=>locale.value.toLowerCase().startsWith('vi'))
const status=ref<{review_only:boolean;upload_tasks:number;receipts:number;files:number}|null>(null)
const failed=ref(false)
onMounted(async()=>{try{const r=await fetch('/api/settings/migration-status',{credentials:'same-origin',cache:'no-store'});if(!r.ok)throw Error();status.value=await r.json()}catch{failed.value=true}})
</script>
<template>
<aside v-if="status?.review_only" class="rounded-xl border border-amber-500/50 bg-amber-500/5 p-4 mb-4" role="status">
 <h2 class="font-semibold">{{vi?'Dữ liệu V1 cần rà soát':'V1 migration review'}}</h2>
 <p class="text-sm mt-1">{{vi?'Metadata gốc được giữ nguyên. Những mục chưa xác minh đang được cách ly; không tự tải lại, không tự xóa hoặc gán mã Telegram. Bạn vẫn có thể tạo tác vụ mới.':'Original metadata is preserved. Unresolved items are quarantined: no automatic replay, deletion or reassignment of Telegram IDs. New tasks remain available.'}}</p>
 <p class="text-sm mt-2">{{vi?'Tác vụ cũ':'Legacy tasks'}}: {{status.upload_tasks}} · {{vi?'Lượt ghi nhận chunk':'Chunk receipts'}}: {{status.receipts}} · {{vi?'Tệp thiếu tham chiếu':'Files missing references'}}: {{status.files}}</p>
</aside>
<p v-else-if="failed" class="text-sm opacity-70 mb-3">{{vi?'Chưa đọc được trạng thái rà soát migration.':'Migration review status is unavailable.'}}</p>
</template>
