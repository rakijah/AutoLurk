import { get } from './api';
import type { Collection } from './types';

/** The known collections, the ones Twitch recommends first. */
export const listCollections = () => get<Collection[]>('collections');

/** Looks up a typed collection slug or link. */
export const lookUpCollection = (typed: string) =>
  get<Collection>(`collections/lookup?name=${encodeURIComponent(typed.trim())}`);
