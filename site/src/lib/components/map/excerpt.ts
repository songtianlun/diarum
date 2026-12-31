import { getDiaryByDateResult } from '$lib/api/diaries';

const LENGTH = 160;

/** The beginning of a day's entry, as plain text. */
export interface Excerpt {
	state: 'loading' | 'ready' | 'none' | 'error';
	text: string;
}

function plainText(html: string): string {
	const doc = new DOMParser().parseFromString(html, 'text/html');
	// Blocks run together in textContent; keep a space between them.
	doc.querySelectorAll('p, li, h1, h2, h3, h4, blockquote, pre, br').forEach((node) => node.append(' '));
	return (doc.body.textContent ?? '').replace(/\s+/g, ' ').trim();
}

export async function loadExcerpt(day: string): Promise<Excerpt> {
	const result = await getDiaryByDateResult(day);
	if (result.status !== 'found') return { state: result.status === 'error' ? 'error' : 'none', text: '' };
	const text = plainText(result.diary.content ?? '');
	return { state: 'ready', text: text.length > LENGTH ? `${text.slice(0, LENGTH)}…` : text };
}
