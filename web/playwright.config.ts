/* R16.7's visual-regression harness.
 *
 * The suite runs against the *built* bundle served by `vite preview`, not
 * against `vite dev`: dev serves the source with HMR transforms, and the thing
 * shipping is the file `go:embed` puts inside the binary. `make test-web`
 * builds first, so what Playwright screenshots is byte-identical to what
 * `pgsi serve` serves.
 *
 * Two projects: chromium and webkit. Chromium is the engine the suite shipped
 * with; webkit is §5-D10's "Add webkit in Phase 5" resolution pulled forward
 * at the coordinator's request (2026-12-05). Firefox stays out: the third
 * engine triples the screenshot matrix and the flake rate for no extra
 * coverage of the requirements, which is what §5-D10 originally ruled and
 * still rules for firefox alone. The template gained {projectName} so the two
 * projects keep separate baseline trees — without it both projects compare
 * against the same png and the second one always fails. CI on a linux runner
 * renders fonts differently from macOS anyway — hence the generous
 * maxDiffPixelRatio.
 */

import { defineConfig, devices } from "@playwright/test";

const PORT = 4173;
const BASE_URL = `http://127.0.0.1:${PORT}`;

export default defineConfig({
  testDir: "./e2e",
  // Screenshots are committed: a diff in review *is* the visual review.
  snapshotDir: "./e2e/__snapshots__",
  snapshotPathTemplate: "{snapshotDir}/{testFileDir}/{projectName}/{arg}{ext}",
  outputDir: "./e2e/.artifacts",
  fullyParallel: true,
  forbidOnly: Boolean(process.env.CI),
  retries: process.env.CI ? 1 : 0,
  reporter: [
    ["list"],
    ["html", { outputFolder: "./e2e/report", open: "never" }],
    ["junit", { outputFile: "./e2e/report/junit.xml" }],
  ],
  use: {
    baseURL: BASE_URL,
    viewport: { width: 1440, height: 900 },
    // Fixed scale factor: a Retina capture and a CI capture must produce the
    // same pixels or every diff is noise.
    deviceScaleFactor: 1,
    reducedMotion: "reduce",
    screenshot: "only-on-failure",
    trace: "retain-on-failure",
  },
  webServer: {
    // `--host 127.0.0.1` is not cosmetic: vite preview defaults to binding
    // `localhost`, which on macOS resolves to ::1 first, and Playwright's
    // readiness probe against 127.0.0.1 then times out.
    command: `npm run preview -- --host 127.0.0.1 --port ${PORT} --strictPort`,
    url: BASE_URL,
    reuseExistingServer: !process.env.CI,
    timeout: 60_000,
  },
  // The viewport lives in `use` above and nowhere else. This line used to
  // spread devices["Desktop Chrome"], and a device descriptor carries its own
  // viewport (1280x720) -- and a project-level `use` wins over the
  // config-level one, so the suite screenshotted 1280 wide while `use` above
  // documented 1440. Naming browserName keeps the single viewport the file
  // already declares and drops the device fields (a Windows UA, a 1920x1080
  // screen) that a desktop screenshot never consults; `src/` reads neither.
  projects: [
    { name: "chromium", use: { browserName: "chromium" } },
    { name: "webkit", use: { browserName: "webkit" } },
  ],
});
