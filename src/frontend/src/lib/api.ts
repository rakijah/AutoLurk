type Method = 'POST' | 'PUT' | 'DELETE';

let account = '';
let server = '';
let token = '';
let unauthorized = () => {};

export class ApiError extends Error {
  constructor(
    message: string,
    readonly status: number,
  ) {
    super(message);
  }
}

export const setApiAccount = (id: string) => (account = id);

/** Sends requests to another origin than the page's. */
export const setApiServer = (origin: string) => (server = origin);

/** Sends a login with every request, instead of the cookie of the page. */
export const setApiToken = (value: string) => (token = value);

/** Called when the server wants a login. */
export const onUnauthorized = (handler: () => void) => (unauthorized = handler);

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
  const headers: Record<string, string> = {};
  if (body !== undefined) headers['Content-Type'] = 'application/json';
  if (token) headers.Authorization = `Bearer ${token}`;
  let response: Response;
  try {
    response = await fetch(`${server}/api/${path}`, {
      method,
      headers,
      // The login cookie of the web interface isn't meant for the extension.
      credentials: server ? 'omit' : 'same-origin',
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
    if (response.status === 401) unauthorized();
    throw new ApiError(message ?? `The server answered ${response.status}`, response.status);
  }
  return response;
}

export const errorText = (error: unknown) => (error instanceof Error ? error.message : String(error));
