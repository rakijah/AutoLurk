import { get } from './api';

/** Stream tags matching a search. */
export const searchTags = async (query: string) =>
  (await get<string[]>(`tags?query=${encodeURIComponent(query)}`)).map((name) => ({ name }));
