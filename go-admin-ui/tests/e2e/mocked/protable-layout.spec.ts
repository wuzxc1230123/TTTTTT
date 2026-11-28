import { test, expect } from '@playwright/test'
import { authenticate, installApiMocks } from './fixtures'
import { searchToggle } from './support/protable'

/**
 * How a list page divides itself up.
 *
 * Two groups of controls with different jobs: the search form decides which
 * rows are on screen, and the toolbar acts on the rows that already are. They
 * are two cards with the page showing between them, rather than one surface
 * with a rule drawn through it.
 *
 * Rendered geometry rather than class names, because a rule that stops applying
 * -- overridden, or dropped in a refactor -- leaves the markup looking right.
 */
test.describe('list page layout', () => {
  test.beforeEach(async({ page, context }) => {
    await authenticate(context)
    await installApiMocks(page)
    await page.setViewportSize({ width: 1280, height: 720 })
    await page.goto('/#/admin/sys-role')
    await page.waitForSelector('.el-table__row')
    await page.waitForTimeout(600)
  })

  test('the query and the data are separate cards', async({ page }) => {
    const search = await page.locator('.pro-table__search-panel').boundingBox()
    const data = await page.locator('.pro-table__data-panel').boundingBox()

    const gap = data!.y - (search!.y + search!.height)
    expect(gap, `panels are ${gap}px apart`).toBeGreaterThan(4)

    // Both are drawn surfaces, not bare regions of the page: a gap between two
    // things with no edges of their own is just white space.
    for (const panel of ['.pro-table__search-panel', '.pro-table__data-panel']) {
      const border = await page.locator(panel).evaluate(el => {
        const style = getComputedStyle(el as HTMLElement)
        return { width: parseFloat(style.borderTopWidth), colour: style.borderTopColor }
      })
      expect(border.width, `${panel} has an edge`).toBeGreaterThan(0)
      expect(border.colour, `${panel}'s edge is not transparent`).not.toBe('rgba(0, 0, 0, 0)')
    }
  })

  test('the search buttons sit at the right edge, over the table', async({ page }) => {
    const table = await page.locator('.el-table').boundingBox()
    const actions = page.locator('.pro-table__search-actions')
    // The last button, not the cell holding it: a cell in the right-hand column
    // ends at the right edge whichever way its contents are packed.
    const lastButton = await actions.locator('.el-button').last().boundingBox()

    const buttonsEnd = lastButton!.x + lastButton!.width
    const tableEnd = table!.x + table!.width

    // Within the card's padding of the same edge the toolbar, the row actions
    // and the pager all end on.
    expect(Math.abs(buttonsEnd - tableEnd), `buttons end at ${buttonsEnd}, table at ${tableEnd}`)
      .toBeLessThanOrEqual(24)
  })

  test('the search form stays on the left', async({ page }) => {
    const search = await page.locator('.pro-table__search').boundingBox()
    const firstField = await page.locator('.pro-table__search .el-form-item').first().boundingBox()

    // Filters are read left to right like the labels they carry; only the
    // actions moved.
    expect(firstField!.x - search!.x, 'the first filter starts at the left').toBeLessThan(20)
  })

  /**
   * sys-role carries three filters and the panel is three columns wide at this
   * size, one of which belongs to the buttons. The panel defaults to showing
   * every filter -- the buttons wrap to a second row to make room -- and the
   * toggle is what collapses the overflow back to a single row, not what
   * reveals it.
   */
  test('every filter shows by default, and the toggle collapses the overflow', async({ page }) => {
    const fields = page.locator('.pro-table__search .el-form-item')
    await expect(fields).toHaveCount(3)
    await expect(fields.nth(2), 'the third filter shows without expanding').toBeVisible()

    // 收起：溢出的筛选藏起来，按钮回到与首行筛选平齐的一行。
    await searchToggle(page, '收起').click()
    await expect(fields.nth(2), 'collapsing hides the third filter').toBeHidden()
    const first = await fields.first().boundingBox()
    const actions = await page.locator('.pro-table__search-actions').boundingBox()
    expect(Math.abs(actions!.y - first!.y), 'the buttons are on the filter row').toBeLessThan(20)

    await searchToggle(page).click()
    await expect(fields.nth(2), 'expanding shows it again').toBeVisible()
  })
})

/**
 * A field two columns wide surviving the collapse on its own is covered in
 * tests/unit/components/protable-search.spec.ts (collapseTo with a leading
 * wide span). No surviving page leads with a wide field any more -- the
 * operation-log page that did is gone -- so there is nothing left to assert
 * here at full page scale.
 */

test.describe('a search panel with room for every filter', () => {
  test('offers no toggle', async({ page, context }) => {
    await authenticate(context)
    await installApiMocks(page)
    await page.setViewportSize({ width: 1280, height: 720 })
    // sys-menu has two filters, which fit beside the buttons at this width.
    await page.goto('/#/admin/sys-menu')
    await page.waitForSelector('.el-table__row')

    await expect(page.locator('.pro-table__search .el-form-item')).toHaveCount(2)
    await expect(searchToggle(page)).toHaveCount(0)
  })
})
