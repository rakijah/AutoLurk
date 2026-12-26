import { getRoot, sendRoot, setApiAccount } from './api';
import { live } from './live.svelte';
import type { Account } from './types';

const STORAGE_KEY = 'account';

class Accounts {
  list = $state.raw<Account[]>([]);
  current = $state('');
  private requested = 0;
  private applied = 0;

  /** Responses older than the shown list are ignored. */
  async load() {
    const request = ++this.requested;
    const list = await getRoot<Account[]>('accounts');
    if (request <= this.applied) return;
    this.applied = request;
    this.list = list;
  }

  /** Picks the wanted account if it exists, else the last used one, else the first. */
  resolve(wanted: string): string {
    const ids = this.list.map((a) => a.id);
    for (const id of [wanted, localStorage.getItem(STORAGE_KEY) ?? '']) if (ids.includes(id)) return id;
    return ids[0] ?? '';
  }

  select(id: string) {
    this.current = id;
    setApiAccount(id);
    live.setAccount(id);
    localStorage.setItem(STORAGE_KEY, id);
  }

  /** Forgets everything after a logout. */
  reset() {
    this.applied = this.requested;
    this.list = [];
    this.current = '';
    setApiAccount('');
    live.stop();
  }

  async add(): Promise<string> {
    const { id } = await (await sendRoot('POST', 'accounts')).json();
    await this.load();
    return id;
  }

  async remove(id: string) {
    await sendRoot('DELETE', `accounts/${id}`);
    await this.load();
  }

  async setPaused(id: string, paused: boolean) {
    await sendRoot('POST', `accounts/${id}/${paused ? 'pause' : 'resume'}`);
    await this.load();
  }

  async reorder(ids: string[]) {
    // Shown at once; the server's order replaces it.
    this.applied = this.requested;
    this.list = ids.map((id) => this.list.find((a) => a.id === id)!).filter(Boolean);
    try {
      await sendRoot('PUT', 'accounts/order', { ids });
    } finally {
      await this.load();
    }
  }

  label(account: Account): string {
    if (!account.username) return `Account ${this.list.indexOf(account) + 1} (not logged in)`;
    return account.loggedIn ? account.username : `${account.username} (logged out)`;
  }
}

export const accounts = new Accounts();
