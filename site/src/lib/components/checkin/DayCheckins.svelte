<script lang="ts">
	import { t } from '$lib/i18n';
	import { checkinsRevision, listCheckins, type CheckinPoint } from '$lib/api/checkins';
	import { formatClock } from '$lib/components/map/photos';
	import CheckinSheet from './CheckinSheet.svelte';

	/** The places of a diary day, and a button to add one. */
	let { date, centered = false }: { date: string; centered?: boolean } = $props();

	let points = $state.raw<CheckinPoint[]>([]);
	let adding = $state(false);
	let request = 0;

	// The day's story reads forwards.
	const manual = $derived(points.filter((point) => point.source === 'manual').reverse());
	const photos = $derived(points.length - manual.length);

	async function load(day: string) {
		const current = ++request;
		try {
			const result = await listCheckins(day);
			if (current === request) points = result;
		} catch {
			// The entry matters more; its places turn up next time.
		}
	}

	$effect(() => {
		points = [];
		void load(date);
	});

	// Checking in from a quick note, for one, adds to the day on screen.
	let seen = $checkinsRevision;
	$effect(() => {
		if ($checkinsRevision === seen) return;
		seen = $checkinsRevision;
		void load(date);
	});
</script>

<div class="row" class:centered role="group" aria-label={$t('checkin.ofDay')}>
	{#each manual as point (point.id)}
		<a class="chip" href="/map?checkin={encodeURIComponent(point.id)}" title={point.note || $t('photoMap.showOnMap')}>
			<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" aria-hidden="true"><path stroke-linecap="round" stroke-linejoin="round" d="M12 21s-7-6.1-7-11a7 7 0 1114 0c0 4.9-7 11-7 11z" /><circle cx="12" cy="10" r="2.5" /></svg>
			<span class="name">{point.name || $t('checkin.untitled')}</span>
			<span class="time">{formatClock(point.time)}</span>
		</a>
	{/each}
	{#if photos}
		<a class="chip" href="/map?day={date}" title={$t('photoMap.showOnMap')}>
			<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" aria-hidden="true"><path stroke-linecap="round" stroke-linejoin="round" d="M4 16l4.6-4.6a2 2 0 012.8 0L16 16m-2-2l1.6-1.6a2 2 0 012.8 0L20 14M6 20h12a2 2 0 002-2V6a2 2 0 00-2-2H6a2 2 0 00-2 2v12a2 2 0 002 2z" /></svg>
			<span class="name">{$t(photos === 1 ? 'checkin.photosOne' : 'checkin.photos', { count: photos })}</span>
		</a>
	{/if}
	<button type="button" class="chip add" onclick={() => (adding = true)}>
		<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.4" aria-hidden="true"><path stroke-linecap="round" d="M12 5v14M5 12h14" /></svg>
		{$t('checkin.action')}
	</button>
</div>

{#if adding}
	<CheckinSheet
		{date}
		onclose={() => (adding = false)}
		onsaved={() => (adding = false)}
	/>
{/if}

<style>
	.row {
		display: flex;
		flex-wrap: wrap;
		gap: 6px;
		margin-bottom: 12px;
	}

	.centered {
		justify-content: center;
		margin-bottom: 0;
	}

	.chip {
		display: inline-flex;
		align-items: center;
		gap: 5px;
		max-width: 100%;
		height: 30px;
		padding: 0 11px 0 8px;
		border: 1px solid hsl(var(--border) / 0.7);
		border-radius: 999px;
		background: hsl(var(--card) / 0.7);
		color: hsl(var(--foreground));
		font-family: inherit;
		font-size: 12px;
		transition: background-color 0.15s ease;
	}

	.chip:hover {
		background: hsl(var(--muted));
	}

	.chip:focus-visible {
		outline: 2px solid hsl(var(--ring));
		outline-offset: 1px;
	}

	.chip svg {
		flex-shrink: 0;
		width: 14px;
		height: 14px;
		color: hsl(20 74% 50%);
	}

	.name {
		max-width: 12rem;
		overflow: hidden;
		text-overflow: ellipsis;
		white-space: nowrap;
	}

	.time {
		color: hsl(var(--muted-foreground));
		font-variant-numeric: tabular-nums;
	}

	.add {
		border-style: dashed;
		background: transparent;
		color: hsl(var(--muted-foreground));
	}
</style>
