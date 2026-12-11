import { onScopeDispose, ref, watch } from 'vue'

export function useSupportImage() {
  const image = ref<File>()
  const imageInvalid = ref(false)
  function pick(file?: File) {
    if (!file) return
    if (!['image/png', 'image/jpeg'].includes(file.type) || file.size > 3 * 1024 * 1024) {
      imageInvalid.value = true
      return
    }
    imageInvalid.value = false
    image.value = file
  }
  function choose(event: Event) {
    const input = event.target as HTMLInputElement
    pick(input.files?.[0])
    input.value = ''
  }
  function paste(event: ClipboardEvent) {
    const item = Array.from(event.clipboardData?.items ?? []).find(item => item.kind === 'file' && item.type.startsWith('image/'))
    if (!item) return
    event.preventDefault()
    pick(item.getAsFile() ?? undefined)
  }
  function clear() { image.value = undefined; imageInvalid.value = false }
  return { image, imageInvalid, choose, paste, clear }
}

export function useSupportImagePreview(file: () => File | undefined) {
  const preview = ref('')
  const stop = watch(file, (next, _, onCleanup) => {
    if (!next || typeof URL.createObjectURL !== 'function') { preview.value = ''; return }
    const url = URL.createObjectURL(next)
    preview.value = url
    onCleanup(() => URL.revokeObjectURL(url))
  }, { immediate: true })
  onScopeDispose(stop)
  return preview
}
