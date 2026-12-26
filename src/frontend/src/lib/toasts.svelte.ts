export type ToastKind = 'good' | 'bad';

export interface Toast {
  id: number;
  text: string;
  kind: ToastKind;
  /** Gets focus back if the toast is closed while focused and no other toast is left. */
  returnFocus: Element | null;
}

class Toasts {
  list = $state.raw<Toast[]>([]);
  /** Live region text for browsers without ariaNotify. */
  announcement = $state('');
  #next = 0;

  show(text: string, kind: ToastKind = 'good') {
    this.list = [...this.list, { id: ++this.#next, text, kind, returnFocus: document.activeElement }];
    const notify = (document as Document & { ariaNotify?: (text: string, options?: object) => void }).ariaNotify;
    if (notify) {
      notify.call(document, text, { priority: kind === 'bad' ? 'high' : 'normal' });
    } else {
      // Cleared first, so the same text is announced again.
      this.announcement = '';
      queueMicrotask(() => (this.announcement = text));
    }
  }

  dismiss(id: number) {
    this.list = this.list.filter((t) => t.id !== id);
  }
}

export const toasts = new Toasts();

/** Closes on its own after 3 seconds. */
export const toast = (text: string) => toasts.show(text);

/** Stays until closed. */
export const toastError = (text: string) => toasts.show(text, 'bad');
