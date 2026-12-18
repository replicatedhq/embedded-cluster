import { test, expect, Page, FrameLocator, errors } from '@playwright/test';
import { login, vaidateAppAndClusterReady } from '../shared';

test('deploy upgrade', async ({ page }) => {
  test.setTimeout(15 * 60 * 1000); // 15 minutes
  await login(page);
  await runDeployUpgradeWithRetry(page);
  await verifyUpgradeSuccess(page);
});

async function runDeployUpgradeWithRetry(page: Page, maxRetries = 3) {
  for (let i = 0; i < maxRetries; i++) {
    await initiateUpgrade(page);
    const iframe = page.frameLocator('#upgrade-service-iframe');
    await fillConfigForm(iframe);
    await handlePreflightChecks(iframe);
    await deployUpgrade(iframe);
    await waitForClusterUpdate(page);

    // Check for the transient "Upgrade failed" modal (e.g. 404 on binary download)
    const failedModal = page.locator('dialog, .Modal-body').filter({ hasText: 'Upgrade failed' });
    try {
      await failedModal.waitFor({ timeout: 5_000 });
    } catch (e) {
      // Only a timeout means the modal did not appear — upgrade succeeded
      if (e instanceof Error && e.name === 'TimeoutError') {
        return;
      }
      throw e;
    }

    // Modal was found — dismiss it and retry the full deploy flow
    await page.getByRole('button', { name: 'Ok, got it!' }).click();
    await expect(failedModal).not.toBeVisible({ timeout: 5_000 });
    continue;
  }
  throw new Error(`Deploy upgrade failed after ${maxRetries} retries due to transient errors`);
}

async function initiateUpgrade(page: Page) {
  // The admin console only fetches available updates once, when the Version
  // history page mounts. That fetch can hang indefinitely (no upstream
  // timeout), so poll with page reloads instead of waiting for a single fetch.
  const deployButton = page.locator('.available-update-row', { hasText: process.env.APP_UPGRADE_VERSION }).getByRole('button', { name: 'Deploy', exact: true });
  const maxAttempts = 8; // 8 * 90s = 12 min, within the 15 min test timeout
  for (let attempt = 1; attempt <= maxAttempts; attempt++) {
    await page.getByRole('link', { name: 'Version history', exact: true }).click();
    try {
      await deployButton.waitFor({ state: 'visible', timeout: 90 * 1000 });
      await deployButton.click();
      return;
    } catch (e) {
      if (!(e instanceof Error && e.name === 'TimeoutError') || attempt === maxAttempts) {
        throw e;
      }
      console.log(`upgrade version not available after ${attempt} attempt(s), reloading version history page`);
      await page.reload();
    }
  }
}

async function fillConfigForm(iframe: FrameLocator) {
  await expect(iframe.locator('h3')).toContainText('The First Config Group', { timeout: 60 * 1000 }); // can take time to download the kots binary

  const hostnameInput = iframe.locator('#hostname-group').locator('input[type="text"]');
  // the hostname can be either 'initial-hostname.com' or 'updated-hostname.com' if we have run the upgrade multiple times
  await expect(hostnameInput).toHaveValue(process.env.APP_INITIAL_HOSTNAME ? process.env.APP_INITIAL_HOSTNAME : /(initial|updated)-hostname\.com/);
  await hostnameInput.click();
  await hostnameInput.fill('updated-hostname.com');

  await iframe.locator('input[type="password"]').click();
  await iframe.locator('input[type="password"]').fill('updated password');

  await iframe.getByRole('button', { name: 'Next', exact: true }).click();
}

async function handlePreflightChecks(iframe: FrameLocator) {
  await expect(iframe.getByText('Preflight checks', { exact: true })).toBeVisible({ timeout: 30 * 1000 });
  await expect(iframe.getByRole('button', { name: 'Rerun' })).toBeVisible({ timeout: 30 * 1000 });
  await expect(iframe.locator('#app')).toContainText('The Volume Snapshots CRD exists');
  await expect(iframe.getByRole('button', { name: 'Back: Config' })).toBeVisible();
  await iframe.getByRole('button', { name: 'Next: Confirm and deploy' }).click();
}

async function deployUpgrade(iframe: FrameLocator) {
  await expect(iframe.locator('#app')).toContainText('All preflight checks passed');
  await expect(iframe.getByRole('button', { name: 'Back: Preflight checks' })).toBeVisible();
  await iframe.getByRole('button', { name: 'Deploy', exact: true }).click();
}

async function waitForClusterUpdate(page: Page) {
  if (process.env.SKIP_CLUSTER_UPGRADE_CHECK !== 'true') {
    await expect(page.locator('.Modal-body')).toContainText('Cluster update in progress');
    await expect(page.locator('.Modal-body').getByText('Cluster update in progress')).not.toBeVisible({ timeout: 20 * 60 * 1000 });
  }
}

async function verifyUpgradeSuccess(page: Page) {
  // The admin console only fetches available updates once, when the Version
  // history page mounts (see initiateUpgrade), so the list can keep showing
  // the deployed version's row after the upgrade has finished. Poll with page
  // reloads instead of waiting on the stale list.
  const updateRow = page.locator('.available-update-row', { hasText: process.env.APP_UPGRADE_VERSION });
  const maxAttempts = 5; // 5 * 60s = 5 min, the same overall budget as before
  for (let attempt = 1; attempt <= maxAttempts; attempt++) {
    try {
      await expect(updateRow).not.toBeVisible({ timeout: 60 * 1000 });
      break;
    } catch (e) {
      const stale = e instanceof errors.TimeoutError ||
        (e instanceof Error && e.message.startsWith('expect('));
      if (!stale || attempt === maxAttempts) {
        throw e;
      }
      console.log(`upgrade version still listed as available (attempt ${attempt}/${maxAttempts}), reloading`);
      await page.reload();
    }
  }
  await expect(page.locator('.VersionHistoryRow').filter({ hasText: process.env.APP_UPGRADE_VERSION }).filter({ hasText: 'Currently deployed version' })).toBeVisible({ timeout: 90 * 1000 });
  await page.getByRole('link', { name: 'Dashboard', exact: true }).click();
  await expect(page.locator('.VersionCard-content--wrapper')).toContainText(process.env.APP_UPGRADE_VERSION);
  await vaidateAppAndClusterReady(page, expect, 10 * 1000);
}
