import { get } from './api';
import type { Category } from './types';

/** Twitch categories matching a search. */
export const searchCategories = (query: string) =>
  get<Category[]>(`categories?query=${encodeURIComponent(query.trim())}`);
