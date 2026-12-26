/** The stream languages Twitch can filter by. */
const codes = [
  'AR', 'ASL', 'BG', 'CA', 'CS', 'DA', 'DE', 'EL', 'EN', 'ES', 'FI', 'FR', 'HI', 'HU', 'ID', 'IT', 'JA', 'KO', 'MS', 'NL',
  'NO', 'PL', 'PT', 'RO', 'RU', 'SK', 'SV', 'TH', 'TL', 'TR', 'UK', 'VI', 'ZH', 'ZH_HK', 'OTHER',
];

const names = new Intl.DisplayNames('en', { type: 'language' });

export function languageName(code: string) {
  if (code === 'ASL') return 'American Sign Language';
  if (code === 'OTHER') return 'Other';
  return names.of(code.replace('_', '-')) ?? code;
}

export const languages = codes
  .map((code) => ({ code, name: languageName(code) }))
  .sort((a, b) => a.name.localeCompare(b.name, 'en'));
