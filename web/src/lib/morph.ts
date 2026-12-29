/**
 * Moves a card's background from the box it had to the one it has now. Layout is final
 * from the first frame and only this empty layer is transformed, so text never stretches
 * and nothing is laid out again while it runs. `from` includes any transform still in
 * progress, so an interrupted transition continues from where it was.
 */
export function morph(surface: HTMLElement, from: DOMRect) {
  surface.getAnimations().forEach((animation) => animation.cancel())
  if (matchMedia('(prefers-reduced-motion: reduce)').matches) return
  const to = surface.getBoundingClientRect()
  // After a scroll jump on small screens, travelling the whole distance would be distracting.
  const y = Math.abs(from.top - to.top) < 160 ? from.top - to.top : 0
  surface.animate(
    [
      { transform: `translate(${from.left - to.left}px, ${y}px) scale(${from.width / to.width}, ${from.height / to.height})` },
      { transform: 'none' },
    ],
    { duration: 380, easing: 'cubic-bezier(0.22, 0.8, 0.24, 1)' },
  )
}
