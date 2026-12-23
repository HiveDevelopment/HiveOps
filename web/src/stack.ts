import type { Directive } from 'vue'

// On a phone a table becomes one card per row (see table.stack in style.css). Each
// cell then needs its column heading, which this copies from the table head.
function label(table: HTMLTableElement) {
  table.classList.add('stack')
  const names = Array.from(table.tHead?.rows[0]?.cells || [], cell => cell.querySelector('.sr-only') ? '' : cell.textContent?.trim() || '')
  for (const body of Array.from(table.tBodies)) for (const row of Array.from(body.rows)) Array.from(row.cells).forEach((cell, i) => {
    const name = cell.colSpan > 1 ? '' : names[i] || ''
    if (cell.dataset.label !== name) cell.dataset.label = name
  })
}
export const stack: Directive<HTMLTableElement> = { mounted: label, updated: label }
