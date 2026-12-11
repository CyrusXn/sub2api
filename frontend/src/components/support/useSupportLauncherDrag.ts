import { computed, onMounted, onUnmounted, ref, watch, type Ref } from 'vue'

type Position = { x: number; y: number }

export function useSupportLauncherDrag<T extends HTMLElement>(storageKey: Ref<string>) {
  const launcher = ref<T>()
  const position = ref<Position>()
  const dragging = ref(false)
  const holding = ref(false)
  const launcherStyle = computed(() => position.value ? {
    left: `${position.value.x}px`, top: `${position.value.y}px`, right: 'auto', bottom: 'auto',
  } : undefined)
  let gesture: { id: number; pointer: Position; origin: Position } | undefined
  let suppressClick = false

  function fit({ x, y }: Position): Position {
    const element = launcher.value
    if (!element) return { x, y }
    const clamp = (value: number, space: number) => Math.min(Math.max(0, space - 8), Math.max(8, value))
    return { x: clamp(x, document.documentElement.clientWidth - element.offsetWidth), y: clamp(y, window.innerHeight - element.offsetHeight) }
  }
  function restorePosition() {
    position.value = undefined
    try {
      const saved = JSON.parse(localStorage.getItem(storageKey.value) ?? 'null')
      if (Number.isFinite(saved?.x) && Number.isFinite(saved?.y)) position.value = fit(saved)
    } catch { /* 位置不可读取时保留默认位置 */ }
  }
  function keepInViewport() {
    if (position.value) position.value = fit(position.value)
  }
  function startDrag(event: PointerEvent) {
    if (gesture || event.button !== 0 || !event.isPrimary || !launcher.value) return
    suppressClick = false
    holding.value = true
    const { left, top } = launcher.value.getBoundingClientRect()
    gesture = { id: event.pointerId, pointer: { x: event.clientX, y: event.clientY }, origin: { x: left, y: top } }
    launcher.value.setPointerCapture(event.pointerId)
  }
  function moveDrag(event: PointerEvent) {
    if (!gesture || gesture.id !== event.pointerId) return
    const dx = event.clientX - gesture.pointer.x
    const dy = event.clientY - gesture.pointer.y
    if (!dragging.value && Math.hypot(dx, dy) < 6) return
    dragging.value = true
    position.value = fit({ x: gesture.origin.x + dx, y: gesture.origin.y + dy })
  }
  function endDrag(event: PointerEvent) {
    if (!gesture || gesture.id !== event.pointerId) return
    gesture = undefined
    holding.value = false
    if (!dragging.value) return
    dragging.value = false
    suppressClick = true
    try { localStorage.setItem(storageKey.value, JSON.stringify(position.value)) } catch { /* 无痕模式仅在本页保留 */ }
  }
  function preventDragClick(event: MouseEvent) {
    if (!suppressClick || event.detail === 0) return
    suppressClick = false
    event.preventDefault()
  }
  watch(storageKey, restorePosition)
  watch(launcher, keepInViewport, { flush: 'post' })
  onMounted(() => {
    restorePosition()
    window.addEventListener('resize', keepInViewport)
  })
  onUnmounted(() => window.removeEventListener('resize', keepInViewport))
  return { launcher, launcherStyle, holding, dragging, startDrag, moveDrag, endDrag, preventDragClick, keepInViewport }
}
