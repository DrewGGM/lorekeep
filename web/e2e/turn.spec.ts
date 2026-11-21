import { expect, test } from '@playwright/test'

// The critical path of US-6 with the fake model (testing strategy, TG3): the
// tag makes the fake propose end_conversation, which the engine applies.
test('a turn with Maren shows the system line, then the speech', async ({ page }) => {
  await page.goto('/')
  await expect(page.getByRole('heading', { name: 'Relay Hall' })).toBeVisible()

  await page.getByLabel('Character').selectOption({ label: 'Maren Ostry' })
  await page.getByLabel('What you say').fill('Good evening. [[propose:end_conversation]]')
  await page.getByRole('button', { name: 'Speak' }).click()

  const turn = page.getByRole('listitem').last()
  await expect(turn).toHaveAttribute('data-status', 'done')
  await expect(turn.locator('.system')).toHaveText('Applied: end_conversation')
  await expect(turn.locator('.speech')).not.toBeEmpty()
  await expect(turn.locator('p')).toHaveClass(['player', 'system', 'speech'])
})
