/**
 * Apply a theme immediately without triggering CSS transition lag across the DOM.
 * @param {string} themeId
 */
export function applyTheme(themeId) {
  if (!themeId) return
  const root = document.documentElement
  root.classList.add('theme-switching')
  root.setAttribute('data-theme', themeId)
  localStorage.setItem('app-theme', themeId)

  // Flush style recalculation synchronously while transitions are disabled.
  void root.offsetHeight

  if (typeof requestAnimationFrame === 'function') {
    requestAnimationFrame(() => {
      root.classList.remove('theme-switching')
    })
  } else {
    root.classList.remove('theme-switching')
  }
}
