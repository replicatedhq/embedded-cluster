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
      if (!(error instanceof errors.TimeoutError)) {
        throw error;
      }
      // A slow-but-successful login can time out the #app assertion while the
      // session is already authenticated; reloading would then never show the
      // password form again. Accept the authenticated state instead.
      const appText = await page
        .locator('#app')
        .innerText({ timeout: 5_000 })
        .catch(() => 'Log in');
      if (!appText.includes('Log in')) {
        return;
      }
      if (attempt === 3) {
        throw error;
      }
      console.log(`login timed out (attempt ${attempt}/3), reloading`);
    }
  }
};
