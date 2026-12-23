import type { Directive } from 'vue'

// Fades an element in the first time it scrolls into view (see [data-reveal] in
// style.css). Nothing is hidden for people who prefer less motion, or in a browser
// that cannot tell when an element comes into view.
let observer: IntersectionObserver | undefined
const still = () => typeof IntersectionObserver === 'undefined' || window.matchMedia('(prefers-reduced-motion: reduce)').matches

function show(entries: IntersectionObserverEntry[]) {
  // What appears together follows one after another, but never late.
  entries.filter(e => e.isIntersecting).forEach((entry, i) => {
    const el = entry.target as HTMLElement
    observer?.unobserve(el)
    el.style.setProperty('--reveal-delay', `${Math.min(i, 5) * 60}ms`)
    el.dataset.reveal = 'play'
    const done = (event: AnimationEvent) => {
      if (event.target !== el) return
      el.removeEventListener('animationend', done)
      delete el.dataset.reveal; el.style.removeProperty('--reveal-delay')
    }
    el.addEventListener('animationend', done)
  })
}
export const reveal: Directive<HTMLElement> = {
  mounted(el) {
    if (still()) return
    observer ??= new IntersectionObserver(show)
    el.dataset.reveal = 'wait'
    observer.observe(el)
  },
  unmounted(el) { observer?.unobserve(el) },
}
