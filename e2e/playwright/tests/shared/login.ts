import { Page, expect, errors } from '@playwright/test';

export const login = async (page: Page, password = 'password') => {
  // CMX ingress can stall an asset request even after the HTML loads. Reload
  // before that request consumes the entire test timeout.
  for (let attempt = 1; attempt <= 3; attempt++) {
    try {
      await page.goto('/', { timeout: 30_000 });
      await page.getByPlaceholder('password').click({ timeout: 30_000 });
      await page.getByPlaceholder('password').fill(password);
      await page.getByRole('button', { name: 'Log in' }).click({ timeout: 30_000 });
      await expect(page.locator('#app')).not.toContainText('Log in', { timeout: 10 * 1000 });
      return;
    } catch (error) {
      if (!(error instanceof errors.TimeoutError) || attempt === 3) {
        throw error;
      }
      console.log(`login timed out (attempt ${attempt}/3), reloading`);
    }
  }
};
