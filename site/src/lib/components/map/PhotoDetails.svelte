<script lang="ts">
	import { t } from '$lib/i18n';
	import { getDiaryByDateResult } from '$lib/api/diaries';
	import { formatCoordinates, formatDay, formatTaken, type MapPhoto } from './photos';

	/** Shown under a photo in the lightbox: when, where and its day's entry. */
	let { photo, onopen }: { photo: MapPhoto; onopen: (day: string) => void } = $props();

	const EXCERPT = 160;

	// The entries it is in; a photo without one still leads to its day.
	const days = $derived(photo.diaries.length ? photo.diaries : [photo.day]);
	let day = $state('');
	let excerpt: { day: string; state: 'loading' | 'ready' | 'none' | 'error'; text: string } | null = $state(null);

	$effect(() => {
		day = days.includes(photo.day) ? photo.day : days[0];
	});

	function plainText(html: string): string {
		const doc = new DOMParser().parseFromString(html, 'text/html');
		// Blocks run together in textContent; keep a space between them.
		doc.querySelectorAll('p, li, h1, h2, h3, h4, blockquote, pre, br').forEach((node) => node.append(' '));
		return (doc.body.textContent ?? '').replace(/\s+/g, ' ').trim();
	}

	$effect(() => {
		const current = day;
		if (!current) return;
		let stale = false;
		excerpt = { day: current, state: 'loading', text: '' };
		void getDiaryByDateResult(current).then((result) => {
			if (stale) return;
			if (result.status === 'found') {
				const text = plainText(result.diary.content ?? '');
				excerpt = { day: current, state: 'ready', text: text.length > EXCERPT ? `${text.slice(0, EXCERPT)}…` : text };
			} else {
				excerpt = { day: current, state: result.status === 'error' ? 'error' : 'none', text: '' };
			}
		});
		return () => {
			stale = true;
		};
	});
</script>

<div class="details">
	<div class="meta">
		<span class="when">{photo.taken ? $t('photoMap.takenAt', { time: formatTaken(photo.taken) }) : formatDay(photo.day)}</span>
		<a href="https://www.openstreetmap.org/?mlat={photo.lat}&mlon={photo.lng}#map=16/{photo.lat}/{photo.lng}" target="_blank" rel="noopener noreferrer" title={$t('photoMap.openInOsm')}>
			<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" aria-hidden="true"><path stroke-linecap="round" stroke-linejoin="round" d="M12 21s-7-6.1-7-11a7 7 0 1114 0c0 4.9-7 11-7 11z" /><circle cx="12" cy="10" r="2.5" /></svg>
			{formatCoordinates(photo.lat, photo.lng)}
		</a>
	</div>

	{#if days.length > 1}
		<div class="days">
			{#each days as candidate (candidate)}
				<button type="button" class:active={candidate === day} aria-pressed={candidate === day} onclick={() => (day = candidate)}>{formatDay(candidate)}</button>
			{/each}
		</div>
	{/if}

	{#if day}
		<button type="button" class="entry" onclick={() => onopen(day)}>
			<span class="entry-text">
				<strong>{$t('photoMap.diaryOf', { date: formatDay(day) })}</strong>
				<span class="excerpt">
					{#if !excerpt || excerpt.state === 'loading'}…
					{:else if excerpt.state === 'none'}{$t('photoMap.noDiary')}
					{:else if excerpt.state === 'error'}{$t('photoMap.diaryFailed')}
					{:else}{excerpt.text || $t('photoMap.noText')}{/if}
				</span>
			</span>
			<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.4" aria-hidden="true"><path stroke-linecap="round" stroke-linejoin="round" d="M9 5l7 7-7 7" /></svg>
		</button>
	{/if}
</div>

<style>
	.details {
		max-width: 40rem;
		margin: 0 auto;
		padding: 12px;
		border: 1px solid rgb(255 255 255 / 0.1);
		border-radius: 18px;
		background: rgb(30 26 22 / 0.72);
		backdrop-filter: blur(16px);
		-webkit-backdrop-filter: blur(16px);
		color: #fff;
		font-size: 13px;
	}

	.meta {
		display: flex;
		flex-wrap: wrap;
		align-items: center;
		justify-content: space-between;
		gap: 4px 12px;
		padding: 0 4px;
		color: rgb(255 255 255 / 0.72);
		font-size: 12px;
	}

	.meta a {
		display: inline-flex;
		align-items: center;
		gap: 4px;
		font-variant-numeric: tabular-nums;
	}

	.meta svg {
		width: 13px;
		height: 13px;
	}

	.days {
		display: flex;
		gap: 6px;
		margin-top: 10px;
		overflow-x: auto;
		scrollbar-width: none;
	}

	.days button {
		flex-shrink: 0;
		height: 30px;
		padding: 0 12px;
		border-radius: 999px;
		background: rgb(255 255 255 / 0.1);
		font-size: 12px;
	}

	.days button.active {
		background: #fff;
		color: #2b211a;
	}

	.entry {
		display: flex;
		align-items: center;
		gap: 10px;
		width: 100%;
		margin-top: 10px;
		padding: 10px 12px;
		border-radius: 12px;
		background: rgb(255 255 255 / 0.1);
		text-align: left;
	}

	.entry:hover {
		background: rgb(255 255 255 / 0.17);
	}

	.entry:focus-visible,
	.days button:focus-visible {
		outline: 2px solid #fff;
		outline-offset: 2px;
	}

	.entry > svg {
		width: 16px;
		height: 16px;
		flex-shrink: 0;
		opacity: 0.7;
	}

	.entry-text {
		flex: 1;
		min-width: 0;
	}

	.entry strong {
		display: block;
		font-size: 14px;
		font-weight: 600;
	}

	.excerpt {
		display: -webkit-box;
		-webkit-box-orient: vertical;
		-webkit-line-clamp: 2;
		line-clamp: 2;
		overflow: hidden;
		margin-top: 2px;
		color: rgb(255 255 255 / 0.75);
		line-height: 1.5;
	}
</style>
