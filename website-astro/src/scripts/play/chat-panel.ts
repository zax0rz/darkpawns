export interface ChannelLine {
  channel: string;
  talker: string;
  text: string;
}

export interface ChatPanelOptions {
  chipsEl: HTMLElement;
  listEl: HTMLOListElement;
  emptyEl: HTMLElement;
  onUnreadChange: (count: number) => void;
}

const MAX_LINES_PER_CHANNEL = 80;

export class ChatPanel {
  private chipsEl: HTMLElement;
  private listEl: HTMLOListElement;
  private emptyEl: HTMLElement;
  private onUnreadChange: (count: number) => void;

  private seenChannels: string[] = [];
  private activeChannel = 'all';
  private linesByChannel = new Map<string, ChannelLine[]>();
  private allLines: ChannelLine[] = [];
  private unreadTells = 0;
  private visible = true;

  constructor(opts: ChatPanelOptions) {
    this.chipsEl = opts.chipsEl;
    this.listEl = opts.listEl;
    this.emptyEl = opts.emptyEl;
    this.onUnreadChange = opts.onUnreadChange;
    this.renderChips();
  }

  setVisible(visible: boolean) {
    this.visible = visible;
    if (visible && this.unreadTells > 0) {
      this.unreadTells = 0;
      this.onUnreadChange(0);
      this.renderChips();
    }
  }

  clear() {
    this.seenChannels = [];
    this.activeChannel = 'all';
    this.linesByChannel.clear();
    this.allLines = [];
    this.unreadTells = 0;
    this.onUnreadChange(0);
    this.renderChips();
    this.renderList(true);
  }

  push(line: ChannelLine) {
    const ch = line.channel.toLowerCase();
    if (!this.seenChannels.includes(ch)) {
      this.seenChannels.push(ch);
    }

    const bucket = this.linesByChannel.get(ch) ?? [];
    bucket.push(line);
    if (bucket.length > MAX_LINES_PER_CHANNEL) bucket.shift();
    this.linesByChannel.set(ch, bucket);

    this.allLines.push(line);
    if (this.allLines.length > MAX_LINES_PER_CHANNEL) this.allLines.shift();

    if (ch === 'tell' && !this.visible) {
      this.unreadTells += 1;
      this.onUnreadChange(this.unreadTells);
    }

    this.renderChips();
    const following = this.listEl.scrollHeight - this.listEl.scrollTop - this.listEl.clientHeight < 24;
    this.renderList(following);
  }

  private renderChips() {
    this.chipsEl.replaceChildren();

    const makeChip = (key: string, label: string, badge?: number) => {
      const btn = document.createElement('button');
      btn.type = 'button';
      btn.className = 'channel-chip';
      btn.setAttribute('aria-pressed', this.activeChannel === key ? 'true' : 'false');
      btn.textContent = label;
      if (badge && badge > 0) {
        const count = document.createElement('span');
        count.className = 'chip-badge';
        count.textContent = ` ${badge}`;
        btn.append(count);
      }
      btn.addEventListener('click', () => {
        this.activeChannel = key;
        if (key === 'tell' && this.unreadTells > 0) {
          this.unreadTells = 0;
          this.onUnreadChange(0);
        }
        this.renderChips();
        this.renderList(true);
      });
      return btn;
    };

    this.chipsEl.append(makeChip('all', 'All'));
    for (const ch of this.seenChannels) {
      const label = ch.charAt(0).toUpperCase() + ch.slice(1);
      this.chipsEl.append(makeChip(ch, label, ch === 'tell' ? this.unreadTells : undefined));
    }
  }

  private renderList(scrollToBottom: boolean) {
    const items = this.activeChannel === 'all'
      ? this.allLines
      : (this.linesByChannel.get(this.activeChannel) ?? []);

    this.listEl.replaceChildren();
    this.emptyEl.classList.toggle('hidden', items.length > 0);

    for (const entry of items) {
      const ch = entry.channel.toLowerCase();
      const li = document.createElement('li');
      li.className = ch === 'tell' ? 'chat-line chat-line-tell' : 'chat-line';

      const tag = document.createElement('span');
      tag.className = 'chat-channel';
      tag.textContent = ch;

      li.append(tag, document.createTextNode(' '));

      const cleanText = entry.text.replace(/\x1b\[[0-9;]*[A-Za-z]/g, '').trim();
      const startsWithTalker =
        Boolean(entry.talker) &&
        cleanText.toLowerCase().startsWith(entry.talker.toLowerCase());

      if (entry.talker && !startsWithTalker) {
        const speaker = document.createElement('strong');
        speaker.className = 'chat-talker';
        speaker.textContent = entry.talker;
        li.append(speaker, document.createTextNode(' '));
      }

      li.append(document.createTextNode(cleanText));
      this.listEl.append(li);
    }

    if (scrollToBottom) {
      this.listEl.scrollTop = this.listEl.scrollHeight;
    }
  }
}
