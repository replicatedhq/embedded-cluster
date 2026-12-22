import { defineConfig, devices } from '@playwright/test';

/**
 * Read environment variables from file.
 * https://github.com/motdotla/dotenv
 */
// require('dotenv').config();

/**
 * See https://playwright.dev/docs/test-configuration.
 */
export default defineConfig({
  testDir: './tests',
  /* Reporter to use. See https://playwright.dev/docs/test-reporters */
  reporter: [
    ['line'],
    ['html', { open: 'never' }],
  ],
  /* CMX ingress can stall admin-console asset requests for minutes and outlast
     the in-test login retries; retrying the whole test in CI gets a fresh page
     and a full timeout budget. Local runs stay strict. */
  retries: process.env.CI ? 2 : 0,
  /* Shared settings for all the projects below. See https://playwright.dev/docs/api/class-testoptions. */
  use: {
    /* Base URL to use in actions like `await page.goto('/')`. */
    baseURL: `${process.env.BASE_URL || "http://localhost:30000"}`,

    /*
      To include traces for failed tests, set this to 'retain-on-failure'.
      This is not enabled by default because it's performance heavy.
      See https://playwright.dev/docs/trace-viewer.
    */
    trace: 'retain-on-failure',

    /* Screenshot on failure. */
    screenshot: 'only-on-failure',
  },

  /* Configure projects for major browsers */
  projects: [
    {
      name: 'chromium',
      use: { ...devices['Desktop Chrome'] },
    },
  ],
});
