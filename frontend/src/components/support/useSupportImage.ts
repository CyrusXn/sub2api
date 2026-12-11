import { onScopeDispose, ref, watch } from 'vue'

export function useSupportImage() {
  const images = ref<File[]>([])
  const imageInvalid = ref(false)
  function pick(files: File[]) {
    if (!files.length) return
    const valid = files.filter(file => ['image/png', 'image/jpeg'].includes(file.type) && file.size > 0 && file.size <= 3 * 1024 * 1024)
    imageInvalid.value = valid.length !== files.length
    images.value = [...images.value, ...valid]
  }
  function choose(event: Event) {
    const input = event.target as HTMLInputElement
    pick(Array.from(input.files ?? []))
    input.value = ''
  }
  function paste(event: ClipboardEvent) {
    const clipboard = event.clipboardData
    if (!clipboard) return
    const pictures = Array.from(clipboard.items ?? []).flatMap(item => {
      const file = item.kind === 'file' && item.getAsFile()
      return file && file.type.startsWith('image/') ? [file] : []
    })
    const files = pictures.length ? pictures : Array.from(clipboard.files ?? []).filter(file => file.type.startsWith('image/'))
    if (!files.length) return
    if (!clipboard.getData('text/plain')) event.preventDefault()
    pick(files)
  }
  function remove(index: number) { images.value = images.value.filter((_, i) => i !== index) }
  function clear() { images.value = []; imageInvalid.value = false }
  return { images, imageInvalid, choose, paste, remove, clear }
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
