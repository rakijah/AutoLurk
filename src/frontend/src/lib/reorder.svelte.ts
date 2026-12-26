import { tick } from 'svelte';

/**
 * Drag and arrow-key reordering of a list of keys. Rows need `data-key` and their handles `data-handle`,
 * both set to the key.
 */
export class Reorder {
  dragging = $state<string | null>(null);
  preview = $state.raw<string[] | null>(null);
  announcement = $state('');
  list = $state<HTMLElement>();

  constructor(
    private readonly keys: () => string[],
    private readonly onchange: (keys: string[]) => void,
    private readonly label: (key: string) => string = (key) => key,
  ) {}

  get shown(): string[] {
    return this.preview ?? this.keys();
  }

  /** Moves a key with the arrow keys of its handle. */
  keydown(event: KeyboardEvent, key: string) {
    if (event.key !== 'ArrowUp' && event.key !== 'ArrowDown') return;
    event.preventDefault();
    this.move(key, event.key === 'ArrowUp' ? -1 : 1);
  }

  async move(key: string, offset: number) {
    const keys = this.keys();
    const index = keys.indexOf(key);
    const target = index + offset;
    if (index < 0 || target < 0 || target >= keys.length) return;
    const next = [...keys];
    next.splice(index, 1);
    next.splice(target, 0, key);
    this.onchange(next);
    this.announcement = `${this.label(key)} moved to position ${target + 1} of ${next.length}`;
    await tick();
    this.list?.querySelector<HTMLElement>(`[data-handle="${CSS.escape(key)}"]`)?.focus();
  }

  // Window listeners, because reordering moves the row and its handle would lose pointer capture.
  startDrag(event: PointerEvent, key: string) {
    if (event.button !== 0 || this.dragging) return;
    event.preventDefault();
    this.dragging = key;
    this.preview = this.keys();
    const drag = (e: PointerEvent) => this.drag(e);
    const up = () => finish(true);
    const cancel = () => finish(false);
    const finish = (commit: boolean) => {
      window.removeEventListener('pointermove', drag);
      window.removeEventListener('pointerup', up);
      window.removeEventListener('pointercancel', cancel);
      this.endDrag(commit);
    };
    window.addEventListener('pointermove', drag);
    window.addEventListener('pointerup', up);
    window.addEventListener('pointercancel', cancel);
  }

  private drag(event: PointerEvent) {
    const { dragging, preview, list } = this;
    if (!dragging || !list || !preview) return;
    const others = preview.filter((k) => k !== dragging);
    let index = 0;
    for (const row of list.children as HTMLCollectionOf<HTMLElement>) {
      if (row.dataset.key === dragging) continue;
      const rect = row.getBoundingClientRect();
      if (event.clientY > rect.top + rect.height / 2) index++;
    }
    others.splice(index, 0, dragging);
    if (others.join('\n') !== preview.join('\n')) this.preview = others;
  }

  private endDrag(commit: boolean) {
    if (commit && this.preview && this.preview.join('\n') !== this.keys().join('\n')) this.onchange(this.preview);
    this.dragging = null;
    this.preview = null;
  }
}
