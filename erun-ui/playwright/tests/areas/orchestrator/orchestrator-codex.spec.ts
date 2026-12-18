import { expect, test } from '../../../fixtures/erunApp.js';
import { removeOrchestrator, SEED_TENANT, SEED_ENV_ALPHA } from '../../../fixtures/seedRoot.js';

test('Codex opens again after closing its tab while Claude is available', async ({ app }) => {
  const name = 'codex-reopen';
  const dialog = app.orchestratorDialog;
  try {
    await app.sidebar.newOrchestratorButton().click();
    await dialog.waitForOpen();
    await dialog.toggleEnv(SEED_TENANT, SEED_ENV_ALPHA);
    await dialog.chooseCodex();
    await dialog.create(name);
    await dialog.waitForClosed();
    for (let turn = 0; turn < 2; turn++) {
      await app.sidebar.openOrchestratorSession(name);
      await expect(app.sidebar.orchestratorStatusDot(name, 'running')).toBeVisible();
      // TestCodexResumeWaitsForPreviousDesktop covers contention between desktops.
      // An explicit restart must also release the workspace before resuming.
      if (turn === 0) {
        await app.sidebar.openOrchestratorDialog(name);
        await dialog.footerRestartButton().click();
        await dialog.waitForClosed('Edit orchestrator');
        await expect(app.tabStrip.tab(name)).toHaveCount(1);
        await expect(app.sidebar.orchestratorStatusDot(name, 'running')).toBeVisible();
      }
      await app.tabStrip.closeTab(name);
      await expect(app.sidebar.orchestratorStatusDot(name, 'stopped')).toBeVisible();
    }
  } finally {
    removeOrchestrator(name);
  }
});
