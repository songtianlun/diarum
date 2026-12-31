<script lang="ts">
	import { t } from '$lib/i18n';
	import MediaThumb from '$lib/components/media/MediaThumb.svelte';
	import { inView } from '$lib/components/media/galleryFeed';
	import { daySpan, formatClock, formatCoordinates, formatDay, formatDayRange, type MapCheckin, type MapPhoto, type MapSpot } from './photos';

	let {
		spots,
		canZoom,
		onopen,
		oncheckin,
		onzoom,
		onclose
	}: {
		spots: MapSpot[];
		/** Zooming in would split this group. */
		canZoom: boolean;
		/** The photo at index of the group's photos was picked. */
		onopen: (photos: MapPhoto[], index: number) => void;
		oncheckin: (checkin: MapCheckin) => void;
		onzoom: () => void;
		onclose: () => void;
	} = $props();

	const PAGE = 60;
	const DISMISS = 90;

	let limit = $state(PAGE);
	let scroller: HTMLDivElement | undefined = $state();
	const photos = $derived(spots.filter((spot) => spot.kind === 'photo'));
	const checkins = $derived(spots.filter((spot) => spot.kind === 'checkin'));
	const span = $derived(daySpan(spots));

	$effect(() => {
		void photos;
		limit = PAGE;
		scroller?.scrollTo(0, 0);
	});

	// Pulling the header down puts the sheet away (phones only).
	let pull = $state(0);
	let start: number | null = $state(null);

	function onPointerDown(event: PointerEvent) {
		if (event.pointerType === 'mouse' || (event.target as HTMLElement).closest('button')) return;
		start = event.clientY;
		(event.currentTarget as HTMLElement).setPointerCapture(event.pointerId);
	}

	function onPointerMove(event: PointerEvent) {
		if (start !== null) pull = Math.max(0, event.clientY - start);
	}

	function onPointerEnd(event: PointerEvent) {
		if (start === null) return;
		start = null;
		if (event.type === 'pointerup' && pull > DISMISS) onclose();
		pull = 0;
	}
</script>

<div class="panel" class:pulling={start !== null} style="--pull: {pull}px" role="dialog" aria-label={$t('photoMap.placeSpots')}>
	<header role="presentation" onpointerdown={onPointerDown} onpointermove={onPointerMove} onpointerup={onPointerEnd} onpointercancel={onPointerEnd}>
		<div class="grip" aria-hidden="true"></div>
		<div class="flex items-center gap-2 px-4 pb-3 sm:pt-3">
			<div class="min-w-0 flex-1">
				<h2 class="text-base font-semibold text-foreground">{$t('photoMap.spotCount', { count: spots.length })}</h2>
				{#if span}<p class="text-xs text-muted-foreground truncate">{formatDayRange(span.from, span.to)}</p>{/if}
			</div>
			{#if canZoom}
				<button type="button" class="action" onclick={onzoom}>
					<svg class="w-4 h-4" fill="none" stroke="currentColor" viewBox="0 0 24 24" aria-hidden="true"><path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M21 21l-5.2-5.2M10.5 7.5v6m3-3h-6M18 10.5a7.5 7.5 0 11-15 0 7.5 7.5 0 0115 0z" /></svg>
					{$t('photoMap.zoomHere')}
				</button>
			{/if}
			<button type="button" class="close" aria-label={$t('photoMap.close')} onclick={onclose}>
				<svg class="w-4 h-4" fill="none" stroke="currentColor" viewBox="0 0 24 24" aria-hidden="true"><path stroke-linecap="round" stroke-width="2.2" d="M6 6l12 12M18 6L6 18" /></svg>
			</button>
		</div>
	</header>
	<div class="scroller" bind:this={scroller}>
		{#if checkins.length}
			<ul class="checkins">
				{#each checkins as checkin (checkin.id)}
					<li>
						<button type="button" class="checkin" onclick={() => oncheckin(checkin)}>
							<span class="tick" aria-hidden="true"><svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="3"><path stroke-linecap="round" stroke-linejoin="round" d="M6 12.5l4 4 8-9" /></svg></span>
							<span class="min-w-0 flex-1">
								<strong>{checkin.name || formatCoordinates(checkin.lat, checkin.lng)}</strong>
								<small>{formatDay(checkin.day)} {formatClock(checkin.time)}</small>
							</span>
						</button>
					</li>
				{/each}
			</ul>
		{/if}
		<div class="grid grid-cols-3 gap-1">
			{#each photos.slice(0, limit) as photo, i (photo.id)}
				<button type="button" class="tile" title={photo.title} onclick={() => onopen(photos, i)}>
					<MediaThumb src={photo.thumb} fallback={photo.src} alt={photo.title} live={!!photo.live} />
				</button>
			{/each}
		</div>
		{#if limit < photos.length}
			<div class="h-8" use:inView={{ callback: () => (limit += PAGE), root: scroller, key: limit }}></div>
		{/if}
	</div>
</div>

<style>
	.panel {
		display: flex;
		flex-direction: column;
		overflow: hidden;
		border: 1px solid hsl(var(--border) / 0.7);
		background: hsl(var(--card));
		box-shadow: 0 -6px 34px rgb(0 0 0 / 0.2);
		transform: translateY(var(--pull));
		transition: transform 0.2s ease;
		animation: panel-in 0.26s cubic-bezier(0.2, 0.9, 0.3, 1);
	}

	.panel.pulling {
		transition: none;
	}

	header {
		flex-shrink: 0;
		touch-action: none;
	}

	.grip {
		width: 38px;
		height: 4px;
		margin: 8px auto 8px;
		border-radius: 999px;
		background: hsl(var(--muted-foreground) / 0.35);
	}

	.scroller {
		flex: 1;
		min-height: 0;
		overflow-y: auto;
		overscroll-behavior: contain;
		padding: 0 4px max(4px, env(safe-area-inset-bottom));
	}

	.checkins {
		padding: 0 4px 6px;
	}

	.checkin {
		display: flex;
		align-items: center;
		gap: 10px;
		width: 100%;
		padding: 8px;
		border-radius: 12px;
		text-align: left;
	}

	.checkin:hover {
		background: hsl(var(--muted));
	}

	.checkin:focus-visible {
		outline: 2px solid hsl(var(--ring));
	}

	.tick {
		display: flex;
		flex-shrink: 0;
		align-items: center;
		justify-content: center;
		width: 32px;
		height: 32px;
		border-radius: 999px;
		background: hsl(20 74% 53%);
		color: #fff;
	}

	.tick svg {
		width: 16px;
		height: 16px;
	}

	.checkin strong,
	.checkin small {
		display: block;
		overflow: hidden;
		text-overflow: ellipsis;
		white-space: nowrap;
	}

	.checkin strong {
		color: hsl(var(--foreground));
		font-size: 14px;
		font-weight: 600;
	}

	.checkin small {
		color: hsl(var(--muted-foreground));
		font-size: 12px;
	}

	.tile {
		position: relative;
		aspect-ratio: 1;
		overflow: hidden;
		border-radius: 6px;
	}

	.tile:focus-visible {
		outline: 3px solid hsl(var(--ring));
		outline-offset: -3px;
	}

	.action {
		display: inline-flex;
		align-items: center;
		gap: 5px;
		height: 36px;
		padding: 0 12px;
		border-radius: 999px;
		background: hsl(var(--muted));
		color: hsl(var(--foreground));
		font-size: 13px;
		font-weight: 500;
		white-space: nowrap;
	}

	.close {
		display: flex;
		align-items: center;
		justify-content: center;
		width: 36px;
		height: 36px;
		border-radius: 999px;
		background: hsl(var(--muted));
		color: hsl(var(--muted-foreground));
	}

	@media (min-width: 640px) {
		.grip {
			display: none;
		}
	}

	@keyframes panel-in {
		from {
			opacity: 0;
			transform: translateY(40px);
		}
	}

	@media (prefers-reduced-motion: reduce) {
		.panel {
			animation: none;
		}
	}
</style>
