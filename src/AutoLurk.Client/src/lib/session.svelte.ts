import { getRoot, sendRoot } from './api';

interface SessionInfo {
  passwordSet: boolean;
  loggedIn: boolean;
}

class Session {
  passwordSet = $state(false);
  /** Null until the server has answered. Always true without a password. */
  loggedIn = $state<boolean | null>(null);

  async load() {
    const { passwordSet, loggedIn } = await getRoot<SessionInfo>('session');
    this.passwordSet = passwordSet;
    this.loggedIn = loggedIn;
  }

  async logIn(password: string) {
    await sendRoot('POST', 'session', { password });
    await this.load();
  }

  async logOut() {
    await sendRoot('DELETE', 'session');
    await this.load();
  }

  /** An empty password removes it. */
  async changePassword(current: string, password: string) {
    await sendRoot('PUT', 'password', { current, password });
    await this.load();
  }
}

export const session = new Session();
