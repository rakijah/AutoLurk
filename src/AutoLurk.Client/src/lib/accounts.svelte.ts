import { getRoot, sendRoot, setApiAccount } from './api';
import { live } from './live.svelte';
import type { Account } from './types';

const STORAGE_KEY = 'account';

class Accounts {
  list = $state.raw<Account[]>([]);
  current = $state('');

  async load() {
    this.list = await getRoot<Account[]>('accounts');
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

  async add(): Promise<string> {
    const { id } = await (await sendRoot('POST', 'accounts')).json();
    await this.load();
    return id;
  }

  async remove(id: string) {
    await sendRoot('DELETE', `accounts/${id}`);
    await this.load();
  }

  async reorder(ids: string[]) {
    // Shown at once; the server's order replaces it.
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
