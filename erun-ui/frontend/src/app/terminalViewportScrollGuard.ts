// xterm 5.5's reset() zeroes the viewport's row height until it re-measures two
// animation frames later. A scroll event landing in between makes xterm compute
// 0 / 0 and park the buffer's viewport at NaN, where every relative scroll stays
// NaN and every row renders blank. This swallows viewport scroll events in that
// window; xterm re-syncs scrollTop itself once it has measured.
export class TerminalViewportScrollGuard {
  private viewport: HTMLElement | null = null;
  private settling = false;
  private frame = 0;

  private readonly swallow = (event: Event): void => {
    if (this.settling) {
      event.stopImmediatePropagation();
    }
  };

  // Registered in the capture phase so it runs before xterm's own listener.
  attach(terminalRoot: HTMLElement): void {
    this.detach();
    this.viewport = terminalRoot.querySelector<HTMLElement>('.xterm-viewport');
    this.viewport?.addEventListener('scroll', this.swallow, { capture: true });
  }

  detach(): void {
    this.viewport?.removeEventListener('scroll', this.swallow, { capture: true });
    this.viewport = null;
    this.endSettling();
  }

  // Call right after terminal.reset(). xterm's reset schedules a frame that
  // schedules the re-measure; frames run callbacks in registration order, so the
  // second nested frame here runs after it.
  noteReset(): void {
    this.endSettling();
    this.settling = true;
    this.frame = window.requestAnimationFrame(() => {
      this.frame = window.requestAnimationFrame(() => {
        this.frame = 0;
        this.settling = false;
      });
    });
  }

  private endSettling(): void {
    if (this.frame !== 0) {
      window.cancelAnimationFrame(this.frame);
      this.frame = 0;
    }
    this.settling = false;
  }
}
