import type { Status } from './types';

const RECONNECT_DELAY = 5000;

class Live {
  status = $state.raw<Status | null>(null);
  connected = $state(false);
  now = $state(Date.now());
  private account = '';
  private source: EventSource | null = null;

  constructor() {
    setInterval(() => (this.now = Date.now()), 15_000);
  }

  setAccount(id: string) {
    if (id === this.account) return;
    this.account = id;
    this.status = null;
    this.connected = false;
    this.source?.close();
    this.connect();
  }

  private connect() {
    const source = new EventSource(`/api/accounts/${this.account}/events`);
    this.source = source;
    source.onmessage = (event) => {
      this.status = JSON.parse(event.data);
      this.connected = true;
    };
    source.onerror = () => {
      this.connected = false;
      if (source.readyState === EventSource.CLOSED)
        setTimeout(() => {
          if (this.source === source) this.connect();
        }, RECONNECT_DELAY);
    };
  }
}

export const live = new Live();
