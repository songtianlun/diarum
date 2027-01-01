<script lang="ts">
	import { t } from '$lib/i18n';
	import { deleteCheckin } from '$lib/api/checkins';
	import { loadExcerpt, type Excerpt } from '$lib/components/map/excerpt';
	import { formatCoordinates, formatDay, formatTaken, type MapCheckin } from '$lib/components/map/photos';

	/** A check-in picked on the map: where, when and its day's entry. */
	let {
		checkin,
		onopen,
		onedit,
		ondeleted,
		onclose
	}: {
		checkin: MapCheckin;
		onopen: (day: string) => void;
		onedit: () => void;
		ondeleted: () => void;
		onclose: () => void;
	} = $props();

	let excerpt = $state.raw<Excerpt>({ state: 'loading', text: '' });
	let confirming = $state(false);
	let deleting = $state(false);
	let error = $state('');

	$effect(() => {
		void checkin.id;
		confirming = false;
		error = '';
	});

	const day = $derived(checkin.day);
	$effect(() => {
		let stale = false;
		excerpt = { state: 'loading', text: '' };
		void loadExcerpt(day).then((result) => {
			if (!stale) excerpt = result;
		});
		return () => {
			stale = true;
		};
	});

	async function remove() {
		if (!confirming) {
			confirming = true;
			return;
		}
		deleting = true;
		error = '';
		try {
			await deleteCheckin(checkin.id);
			ondeleted();
		} catch {
			error = $t('checkin.deleteFailed');
		} finally {
			deleting = false;
			confirming = false;
		}
	}
</script>

<div class="card" role="dialog" aria-label={checkin.name || $t('checkin.untitled')}>
	<header>
		<span class="tick" aria-hidden="true"><svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="3"><path stroke-linecap="round" stroke-linejoin="round" d="M6 12.5l4 4 8-9" /></svg></span>
		<div class="min-w-0 flex-1">
			<h2>{checkin.name || $t('checkin.untitled')}</h2>
			<p>{formatTaken(checkin.time)}</p>
		</div>
		<button type="button" class="close" aria-label={$t('photoMap.close')} onclick={onclose}>
			<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.2" aria-hidden="true"><path stroke-linecap="round" d="M6 6l12 12M18 6L6 18" /></svg>
		</button>
	</header>

	{#if checkin.address}<p class="address">{checkin.address}</p>{/if}
	{#if checkin.note}<p class="note">{checkin.note}</p>{/if}

	<button type="button" class="entry" onclick={() => onopen(day)}>
		<span class="min-w-0 flex-1">
			<strong>{$t('photoMap.diaryOf', { date: formatDay(day) })}</strong>
			<span class="excerpt">
				{#if excerpt.state === 'loading'}…
				{:else if excerpt.state === 'none'}{$t('photoMap.noDiary')}
				{:else if excerpt.state === 'error'}{$t('photoMap.diaryFailed')}
				{:else}{excerpt.text || $t('photoMap.noText')}{/if}
			</span>
		</span>
		<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.4" aria-hidden="true"><path stroke-linecap="round" stroke-linejoin="round" d="M9 5l7 7-7 7" /></svg>
	</button>

	<footer>
		<a href="https://www.openstreetmap.org/?mlat={checkin.lat}&mlon={checkin.lng}#map=16/{checkin.lat}/{checkin.lng}" target="_blank" rel="noopener noreferrer" title={$t('photoMap.openInOsm')}>{formatCoordinates(checkin.lat, checkin.lng)}</a>
		<button type="button" onclick={onedit}>{$t('checkin.edit')}</button>
		<button type="button" class="danger" disabled={deleting} onclick={remove}>{$t(confirming ? 'checkin.confirmDelete' : 'checkin.delete')}</button>
	</footer>
	{#if error}<p class="error" role="alert">{error}</p>{/if}
</div>

<style>
	.card {
		padding: 16px 16px max(12px, env(safe-area-inset-bottom));
		border: 1px solid hsl(var(--border) / 0.7);
		border-radius: 22px 22px 0 0;
		background: hsl(var(--card));
		box-shadow: 0 -6px 34px rgb(0 0 0 / 0.2);
		overflow-y: auto;
		animation: card-in 0.26s cubic-bezier(0.2, 0.9, 0.3, 1);
	}

	header {
		display: flex;
		align-items: center;
		gap: 12px;
	}

	.tick {
		display: flex;
		flex-shrink: 0;
		align-items: center;
		justify-content: center;
		width: 40px;
		height: 40px;
		border-radius: 999px;
		background: linear-gradient(135deg, hsl(24 78% 58%), hsl(14 70% 48%));
		color: #fff;
	}

	.tick svg {
		width: 20px;
		height: 20px;
	}

	h2 {
		overflow-wrap: anywhere;
		color: hsl(var(--foreground));
		font-size: 16px;
		font-weight: 600;
		line-height: 1.35;
	}

	header p {
		color: hsl(var(--muted-foreground));
		font-size: 12px;
	}

	.close {
		display: flex;
		flex-shrink: 0;
		align-items: center;
		justify-content: center;
		align-self: flex-start;
		width: 34px;
		height: 34px;
		border-radius: 999px;
		background: hsl(var(--muted));
		color: hsl(var(--muted-foreground));
	}

	.close svg,
	.entry > svg {
		flex-shrink: 0;
		width: 16px;
		height: 16px;
	}

	.address {
		margin-top: 10px;
		color: hsl(var(--muted-foreground));
		font-size: 13px;
		line-height: 1.5;
		overflow-wrap: anywhere;
	}

	.note {
		margin-top: 12px;
		color: hsl(var(--foreground));
		font-size: 14px;
		line-height: 1.6;
		overflow-wrap: anywhere;
		white-space: pre-wrap;
	}

	.entry {
		display: flex;
		align-items: center;
		gap: 10px;
		width: 100%;
		margin-top: 12px;
		padding: 10px 12px;
		border-radius: 14px;
		background: hsl(var(--muted));
		color: hsl(var(--foreground));
		text-align: left;
	}

	.entry strong {
		display: block;
		font-size: 13px;
		font-weight: 600;
	}

	.excerpt {
		display: -webkit-box;
		-webkit-box-orient: vertical;
		-webkit-line-clamp: 2;
		line-clamp: 2;
		overflow: hidden;
		margin-top: 2px;
		color: hsl(var(--muted-foreground));
		font-size: 12px;
		line-height: 1.5;
	}

	footer {
		display: flex;
		align-items: center;
		gap: 4px;
		margin-top: 10px;
		font-size: 12px;
	}

	footer a {
		margin-right: auto;
		color: hsl(var(--muted-foreground));
		font-variant-numeric: tabular-nums;
	}

	footer button {
		min-height: 34px;
		padding: 0 10px;
		border-radius: 10px;
		color: hsl(var(--foreground));
		font-weight: 600;
	}

	footer button:hover {
		background: hsl(var(--muted));
	}

	footer .danger,
	.error {
		color: hsl(0 62% 50%);
	}

	.error {
		font-size: 12px;
	}

	@media (min-width: 640px) {
		.card {
			border-radius: 18px;
		}
	}

	@keyframes card-in {
		from {
			opacity: 0;
			transform: translateY(40px);
		}
	}

	@media (prefers-reduced-motion: reduce) {
		.card {
			animation: none;
		}
	}
</style>
