import { onScopeDispose, readonly, shallowRef } from 'vue'
import { formatAddress, parseAddress, type Address } from './navigation.ts'

type Browser = Pick<Window, 'location' | 'history' | 'addEventListener' | 'removeEventListener'>

/**
 * Keeps the address and the page in step with the native History API. `arrive` runs
 * after Back or Forward. If `mayLeave` refuses, the browser returns to where it was.
 */
export function useNavigation(mayLeave: (to: Address) => boolean, arrive: (to: Address) => void, browser: Browser = window) {
  const { history, location } = browser
  const address = shallowRef(parseAddress(location.pathname))
  // Entries are numbered, so a refused step can be undone in the right direction.
  let position: number = history.state?.position ?? history.length
  history.replaceState({ position }, '', location.pathname)
  let undoing = false

  /** Moves on, or with `replace` corrects an address that is not valid anymore. */
  function go(to: Address, replace = false) {
    address.value = to
    const path = formatAddress(to)
    if (path === location.pathname) return
    if (replace) return history.replaceState({ position }, '', path)
    position++
    history.pushState({ position }, '', path)
  }

  function onPopState(event: PopStateEvent) {
    if (undoing) {
      undoing = false
      return
    }
    const to = parseAddress(location.pathname)
    const target: number = event.state?.position ?? 0
    if (target !== position && !mayLeave(to)) {
      undoing = true
      history.go(position - target)
      return
    }
    position = target
    address.value = to
    arrive(to)
  }
  browser.addEventListener('popstate', onPopState)
  onScopeDispose(() => browser.removeEventListener('popstate', onPopState))

  return { address: readonly(address), go }
}
