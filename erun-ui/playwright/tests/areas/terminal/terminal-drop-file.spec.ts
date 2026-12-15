import { expect, test, withTestBudget } from '../../../fixtures/erunApp.js';
import { SEED_ENV_ALPHA, SEED_TENANT } from '../../../fixtures/seedRoot.js';

// A file dropped onto the terminal is copied into the pod and its path typed,
// exactly like a pasted one. The kubectl copy is mocked; the copy itself is
// Go-tested.

interface InvokeBody {
  method?: string;
  args?: unknown[];
}

interface PastePayload {
  data?: string;
  mimeType?: string;
  name?: string;
}

const REMOTE_PATH = '/home/erun/.codex/attachments/paste-20260101-000000.000000000-shot.png';

// Finder and Explorer deliver a drop as dragover then drop, carrying the files
// on dataTransfer. Reports whether the page accepted the drop (dragover
// cancelled) so an ignored drop is distinguishable from a slow upload.
async function dispatchFileDrop(
  page: import('@playwright/test').Page,
  file: { name: string; type: string; text: string },
): Promise<boolean> {
  return page.evaluate((f) => {
    const target =
      document.querySelector('.terminal .xterm-screen') ?? document.querySelector('.terminal');
    if (!target) {
      return false;
    }
    const transfer = new DataTransfer();
    transfer.items.add(new File([f.text], f.name, { type: f.type }));
    const over = new DragEvent('dragover', {
      dataTransfer: transfer,
      bubbles: true,
      cancelable: true,
    });
    target.dispatchEvent(over);
    target.dispatchEvent(
      new DragEvent('drop', { dataTransfer: transfer, bubbles: true, cancelable: true }),
    );
    return over.defaultPrevented;
  }, file);
}

test.describe('terminal drop of a file', () => {
  test('a file dropped onto the terminal is copied and its path typed into the terminal', async ({
    app,
    page,
  }) => {
    let savePayload: PastePayload | undefined;
    const sentInputs: string[] = [];

    await page.route('**/__erun_invoke', async (route, request) => {
      const body = JSON.parse(request.postData() ?? '{}') as InvokeBody;
      if (body.method === 'SavePastedFile') {
        savePayload = body.args?.[1] ?? {};
        return route.fulfill({
          contentType: 'application/json',
          body: JSON.stringify({ data: { path: REMOTE_PATH } }),
        });
      }
      if (body.method === 'SendSessionInput' && typeof body.args?.[1] === 'string') {
        sentInputs.push(body.args[1]);
      }
      await route.continue();
    });

    // The drop handler is a no-op until a session exists.
    await app.sidebar.openEnvironment(SEED_TENANT, SEED_ENV_ALPHA);

    // Re-dispatch until the session is ready; earlier drops return without an RPC.
    await expect
      .poll(async () => {
        const accepted = await dispatchFileDrop(page, {
          name: 'shot.png',
          type: 'image/png',
          text: 'PNG body',
        });
        return accepted ? savePayload?.mimeType : 'drop not accepted';
      }, withTestBudget())
      .toBe('image/png');

    expect(savePayload?.name).toBe('shot.png');
    expect(savePayload?.data?.length ?? 0).toBeGreaterThan(0);

    await expect
      .poll(() => sentInputs.some((input) => input.includes(REMOTE_PATH)), withTestBudget())
      .toBe(true);
  });
});
