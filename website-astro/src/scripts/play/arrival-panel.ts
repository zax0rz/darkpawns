import { QUESTION_COUNT, type Choice, type Guide } from './arrival.ts';

export interface ArrivalPanelOptions {
  root: HTMLElement;
  /** Answer the game exactly as if the player had typed it. */
  onSend(value: string): void;
  onHide(): void;
}

/** Draws the current guide. All HTML in it comes from arrival.ts, never the server. */
export class ArrivalPanel {
  private root: HTMLElement;
  private shown = '';

  constructor(options: ArrivalPanelOptions) {
    this.root = options.root;
    this.root.addEventListener('click', (e) => {
      const button = (e.target as Element).closest('button');
      if (!button || button.disabled) return;
      if (button.dataset.send === undefined) {
        options.onHide();
        return;
      }
      // One press, one answer: a double-click must not answer the next question.
      const once = this.root.dataset.once === 'true';
      if (once) {
        const buttons = [...this.root.querySelectorAll('button')];
        for (const b of buttons) b.disabled = true;
        // If the game says nothing back, don't leave them dead.
        setTimeout(() => { for (const b of buttons) b.disabled = false; }, 2000);
      }
      options.onSend(button.dataset.send);
    });
  }

  show(guide: Guide | null) {
    this.root.classList.toggle('hidden', !guide);
    const hadFocus = this.root.contains(document.activeElement);
    const html = guide ? this.html(guide) : '';
    // A repeated question redraws too, to switch its buttons back on.
    if (html !== this.shown || this.root.querySelector('button:disabled')) this.root.innerHTML = html;
    this.shown = html;
    // The story can run to several pages, and first things can be tried twice.
    this.root.dataset.once = guide?.step === 'first' || guide?.step === 'story' ? 'false' : 'true';
    if (hadFocus && !this.root.contains(document.activeElement)) {
      this.root.querySelector<HTMLElement>('h2')?.focus({ preventScroll: true });
    }
  }

  private html(guide: Guide): string {
    const send = (c: Choice, value: string) => `type="button" data-send="${value}"`;
    const rows = (guide.list ?? []).map((c) => `<li>
      <button ${send(c, c.send)} class="arrival-pick"><span class="arrival-key" aria-hidden="true">${c.send.toUpperCase()}</span><span><span class="arrival-name">${c.label}</span> <span class="arrival-detail">${c.detail ?? ''}</span></span></button>
      ${c.more ? `<button ${send(c, c.more)} class="arrival-more" aria-label="More about ${c.label}">More</button>` : ''}
    </li>`);
    const buttons = (guide.buttons ?? []).map((c) =>
      `<button ${send(c, c.send)} class="arrival-btn${c.main ? ' main' : ''}">${c.label}${c.detail ? ` <span class="arrival-aside">${c.detail}</span>` : ''}</button>`);
    return [
      guide.question ? `<p class="arrival-count">Question ${guide.question} of ${QUESTION_COUNT}</p>` : '',
      `<h2 id="arrival-heading" tabindex="-1">${guide.heading}</h2>`,
      ...guide.body.map((p) => `<p>${p}</p>`),
      rows.length ? `<ul class="arrival-list">${rows.join('')}</ul>` : '',
      buttons.length ? `<div class="arrival-buttons">${buttons.join('')}</div>` : '',
      ...(guide.aside ?? []).map((p) => `<p class="arrival-aside">${p}</p>`),
      guide.canHide ? '<button type="button" class="arrival-more">Hide this</button>' : '',
    ].join('');
  }
}
