type Method = 'POST' | 'PUT' | 'DELETE';

let account = '';
let server = '';

export const setApiAccount = (id: string) => (account = id);

/** Sends requests to another origin than the page's. */
export const setApiServer = (origin: string) => (server = origin);

/** Requests below are for the selected account. */
export async function get<T>(path: string): Promise<T> {
  return getRoot(`accounts/${account}/${path}`);
}

export async function send(method: Method, path: string, body?: unknown): Promise<Response> {
  return sendRoot(method, `accounts/${account}/${path}`, body);
}

export async function getRoot<T>(path: string): Promise<T> {
  return (await request('GET', path)).json();
}

export async function sendRoot(method: Method, path: string, body?: unknown): Promise<Response> {
  return request(method, path, body);
}

async function request(method: string, path: string, body?: unknown): Promise<Response> {
  let response: Response;
  try {
    response = await fetch(`${server}/api/${path}`, {
      method,
      headers: body === undefined ? undefined : { 'Content-Type': 'application/json' },
      body: body === undefined ? undefined : JSON.stringify(body),
    });
  } catch {
    throw new Error('The server is not reachable');
  }
  if (!response.ok) {
    const message = await response.json().then(
      (data) => data?.message,
      () => null,
    );
    throw new Error(message ?? `The server answered ${response.status}`);
  }
  return response;
}

export const errorText = (error: unknown) => (error instanceof Error ? error.message : String(error));
