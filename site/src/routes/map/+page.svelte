<script lang="ts">
	import { onMount } from 'svelte';
	import { goto, replaceState } from '$app/navigation';
	import { page } from '$app/state';
	import { isAuthenticated } from '$lib/api/client';
	import { fetchPhotoMap, fetchPhotoMapStatus, scanPhotoLocations, type PhotoMapStatus } from '$lib/api/photoMap';
	import { t } from '$lib/i18n';
	import PageHeader from '$lib/components/ui/PageHeader.svelte';
	import Lightbox from '$lib/components/ui/Lightbox.svelte';
	import PhotoMap, { type MapView } from '$lib/components/map/PhotoMap.svelte';
	import TimeFilter from '$lib/components/map/TimeFilter.svelte';
	import PlacePanel from '$lib/components/map/PlacePanel.svelte';
	import PhotoDetails from '$lib/components/map/PhotoDetails.svelte';
	import { BASE_MAPS, baseMap, type BaseMapId } from '$lib/components/map/tiles';
	import { ALL_TIME, inRange, type TimeRange } from '$lib/components/map/timeline';
	import { toMapPhoto, type MapPhoto } from '$lib/components/map/photos';

	const BASE_KEY = 'photoMapBase';
	/** View and time range, to come back to from a diary entry. */
	const VIEW_KEY = 'photoMapView';
	const POLL_MS = 2500;
	/** How close the map opens on a photo linked to from the library. */
	const FOCUS_ZOOM = 16;

	let photos = $state.raw<MapPhoto[]>([]);
	let status = $state.raw<PhotoMapStatus | null>(null);
	let phase = $state<'loading' | 'ready' | 'error'>('loading');
	let error = $state('');

	let range = $state.raw<TimeRange>(ALL_TIME);
	let base = $state<BaseMapId>('osm');
	let initialView = $state.raw<MapView | null>(null);
	let view: MapView | null = null;

	let map = $state<PhotoMap | undefined>();
	let filterHeight = $state(0);
	let place = $state.raw<MapPhoto[] | null>(null);
	let focused = $state<string | null>(null);
	let viewer = $state<{ photos: MapPhoto[]; index: number } | null>(null);
	let menu = $state<'base' | 'status' | null>(null);
	let tilesFailing = $state(false);
	/** The person picked the base map; it is then never switched for them. */
	let baseChosen = false;
	let scanError = $state('');

	const shown = $derived(photos.filter((photo) => inRange(photo.day, range)));
	const days = $derived(photos.map((photo) => photo.day));
	const scanning = $derived(!!status?.running);
	const viewerPhoto = $derived(viewer ? viewer.photos[viewer.index] : undefined);

	function remember() {
		try {
			sessionStorage.setItem(VIEW_KEY, JSON.stringify({ view, range }));
		} catch {
			// Storage may be blocked; the map then opens on all photos.
		}
	}

	function restore() {
		try {
			const stored = localStorage.getItem(BASE_KEY);
			base = baseMap(stored).id;
			baseChosen = base === stored;
			const saved = JSON.parse(sessionStorage.getItem(VIEW_KEY) ?? 'null');
			if ([saved?.view?.lat, saved?.view?.lng, saved?.view?.zoom].every(Number.isFinite)) initialView = saved.view;
			if (typeof saved?.range?.from === 'string' && typeof saved?.range?.to === 'string') range = saved.range;
		} catch {
			// Unreadable state is as good as none.
		}
	}

	async function load() {
		try {
			const result = await fetchPhotoMap();
			photos = result.points.map(toMapPhoto);
			status = result.status;
			if (phase !== 'ready') focusLinked();
			phase = 'ready';
		} catch (reason) {
			// A refresh that fails leaves what is on screen alone.
			if (phase === 'ready') return;
			error = reason instanceof Error ? reason.message : '';
			phase = 'error';
		}
	}

	/** /map?photo=<id>, as linked from the library, opens on that photo. */
	function focusLinked() {
		const id = page.url.searchParams.get('photo');
		const photo = id && photos.find((candidate) => candidate.id === id);
		if (!photo) return;
		initialView = { lat: photo.lat, lng: photo.lng, zoom: FOCUS_ZOOM };
		// The link may lead outside the time range used last.
		if (!inRange(photo.day, range)) range = ALL_TIME;
		focused = photo.id;
	}

	async function poll() {
		if (phase !== 'ready' || document.hidden) return;
		// Photos wait to be read, or are being read: watch the progress.
		if (!status?.running && !status?.pending) return;
		try {
			const next = await fetchPhotoMapStatus();
			if (next.located !== status.located) await load();
			else status = next;
		} catch {
			// Tried again in a moment.
		}
	}

	async function scan() {
		scanError = '';
		try {
			await scanPhotoLocations();
			status = await fetchPhotoMapStatus();
			// A short run may already be over.
			if (!status.running) await load();
		} catch {
			scanError = $t('photoMap.scanFailed');
		}
	}

	function changeRange(next: TimeRange, done: boolean) {
		range = next;
		place = null;
		focused = null;
		if (!done) return;
		remember();
		// Take the user to the photos when none of them is in view.
		requestAnimationFrame(() => {
			if (map && shown.length > 0 && !map.anyVisible()) map.fit();
		});
	}

	function select(group: MapPhoto[]) {
		menu = null;
		focused = group[0].id;
		if (group.length === 1) {
			place = null;
			viewer = { photos: group, index: 0 };
		} else {
			place = group;
		}
	}

	function dismiss() {
		menu = null;
		place = null;
		focused = null;
	}

	function closeViewer() {
		viewer = null;
		if (!place) focused = null;
	}

	function zoomToPlace() {
		const target = place;
		dismiss();
		if (target) map?.fit(target);
	}

	function chooseBase(id: BaseMapId) {
		base = id;
		baseChosen = true;
		menu = null;
		tilesFailing = false;
		try {
			localStorage.setItem(BASE_KEY, id);
		} catch {
			// The choice then lasts for this visit.
		}
	}

	/** Some networks cannot reach a map service: move on to the next by itself, once. */
	function onTiles(failing: boolean) {
		const next = BASE_MAPS[BASE_MAPS.findIndex((candidate) => candidate.id === base) + 1];
		if (failing && !baseChosen && next) base = next.id;
		else tilesFailing = failing;
	}

	function onMove(next: MapView) {
		view = next;
		remember();
		// The link has done its job; reloading should keep the current view.
		if (page.url.searchParams.has('photo')) replaceState('/map', page.state);
	}

	function onKeydown(event: KeyboardEvent) {
		if (event.key !== 'Escape' || viewer) return;
		if (menu) menu = null;
		else if (place) dismiss();
	}

	onMount(() => {
		if (!$isAuthenticated) {
			goto('/login');
			return;
		}
		restore();
		void load();
		const timer = setInterval(poll, POLL_MS);
		return () => clearInterval(timer);
	});
</script>

<svelte:head>
	<title>{$t('photoMap.title')} - Diarum</title>
</svelte:head>

<svelte:window onkeydown={onKeydown} />

<div class="fixed inset-0 flex flex-col bg-background">
	<PageHeader title={$t('photoMap.title')} sticky={false}>
		<a slot="actions" href="/media" class="p-1.5 hover:bg-muted/50 rounded-lg transition-all duration-200" title={$t('photoMap.library')} aria-label={$t('photoMap.library')}>
			<svg class="w-4 h-4" fill="none" stroke="currentColor" viewBox="0 0 24 24" aria-hidden="true">
				<path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M4 16l4.586-4.586a2 2 0 012.828 0L16 16m-2-2l1.586-1.586a2 2 0 012.828 0L20 14m-6-6h.01M6 20h12a2 2 0 002-2V6a2 2 0 00-2-2H6a2 2 0 00-2 2v12a2 2 0 002 2z" />
			</svg>
		</a>
	</PageHeader>

	<main class="relative flex-1 min-h-0 overflow-hidden">
		{#if phase === 'error'}
			<div class="absolute inset-0 flex flex-col items-center justify-center gap-4 p-6 text-center">
				<div>
					<p class="text-lg font-medium text-foreground">{$t('photoMap.loadFailed')}</p>
					{#if error}<p class="mt-1 text-sm text-muted-foreground">{error}</p>{/if}
				</div>
				<button type="button" class="px-4 py-2 text-sm rounded-lg border border-border hover:bg-muted/50" onclick={() => { phase = 'loading'; void load(); }}>{$t('photoMap.retry')}</button>
			</div>
		{:else if phase === 'loading'}
			<div class="absolute inset-0 flex items-center justify-center gap-2 bg-muted/40 text-sm text-muted-foreground" role="status">
				<span class="spinner"></span>{$t('photoMap.loading')}
			</div>
		{:else}
			<PhotoMap
				bind:this={map}
				photos={shown}
				{base}
				{initialView}
				selected={focused}
				inset={{ top: 0, bottom: filterHeight + 12, right: 0 }}
				onselect={select}
				onmove={onMove}
				ontap={dismiss}
				ontileerror={onTiles}
			/>

			<!-- Notices -->
			<div class="absolute inset-x-0 top-9 z-10 flex flex-col items-center gap-2 px-16 pointer-events-none">
				{#if scanning && status}
					<div class="notice" role="status"><span class="spinner"></span>{$t('photoMap.scanning', { done: status.total - status.pending, total: status.total })}</div>
				{/if}
				{#if tilesFailing}
					<button type="button" class="notice pointer-events-auto" onclick={() => (menu = 'base')}>{$t('photoMap.baseMapFailed')}</button>
				{/if}
			</div>

			<!-- Controls -->
			<div class="controls">
				<div class="group">
					<button type="button" aria-label={$t('photoMap.baseMap')} title={$t('photoMap.baseMap')} aria-expanded={menu === 'base'} onclick={() => (menu = menu === 'base' ? null : 'base')}>
						<svg fill="none" stroke="currentColor" viewBox="0 0 24 24" aria-hidden="true"><path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M12 3l9 5-9 5-9-5 9-5zM3 12.5l9 5 9-5M3 17l9 5 9-5" /></svg>
					</button>
					<button type="button" aria-label={$t('photoMap.status')} title={$t('photoMap.status')} aria-expanded={menu === 'status'} onclick={() => (menu = menu === 'status' ? null : 'status')}>
						<svg fill="none" stroke="currentColor" viewBox="0 0 24 24" aria-hidden="true"><circle cx="12" cy="12" r="9" stroke-width="2" /><path stroke-linecap="round" stroke-width="2" d="M12 11v5M12 8h.01" /></svg>
					</button>
					<button type="button" aria-label={$t('photoMap.showAll')} title={$t('photoMap.showAll')} disabled={shown.length === 0} onclick={() => map?.fit()}>
						<svg fill="none" stroke="currentColor" viewBox="0 0 24 24" aria-hidden="true"><path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M4 9V5a1 1 0 011-1h4M15 4h4a1 1 0 011 1v4M20 15v4a1 1 0 01-1 1h-4M9 20H5a1 1 0 01-1-1v-4" /></svg>
					</button>
				</div>
				<!-- Phones pinch instead. -->
				<div class="group hidden sm:flex">
					<button type="button" aria-label={$t('photoMap.zoomIn')} title={$t('photoMap.zoomIn')} onclick={() => map?.zoomBy(1)}>
						<svg fill="none" stroke="currentColor" viewBox="0 0 24 24" aria-hidden="true"><path stroke-linecap="round" stroke-width="2" d="M12 5v14M5 12h14" /></svg>
					</button>
					<button type="button" aria-label={$t('photoMap.zoomOut')} title={$t('photoMap.zoomOut')} onclick={() => map?.zoomBy(-1)}>
						<svg fill="none" stroke="currentColor" viewBox="0 0 24 24" aria-hidden="true"><path stroke-linecap="round" stroke-width="2" d="M5 12h14" /></svg>
					</button>
				</div>
			</div>

			{#if menu}
				<div class="menu">
					{#if menu === 'base'}
						<h2>{$t('photoMap.baseMap')}</h2>
						{#each BASE_MAPS as candidate (candidate.id)}
							<button type="button" class="option" aria-pressed={candidate.id === base} onclick={() => chooseBase(candidate.id)}>
								<span>{$t(`photoMap.bases.${candidate.id}`)}</span>
								{#if candidate.id === base}
									<svg class="w-4 h-4" fill="none" stroke="currentColor" viewBox="0 0 24 24" aria-hidden="true"><path stroke-linecap="round" stroke-linejoin="round" stroke-width="2.5" d="M5 13l4 4L19 7" /></svg>
								{/if}
							</button>
						{/each}
					{:else if status}
						<h2>{$t('photoMap.status')}</h2>
						<dl>
							{#each ['located', 'none', 'pending', 'failed'] as const as key}
								{#if status[key] || key === 'located' || key === 'none'}
									<div><dt>{$t(`photoMap.${key}`)}</dt><dd>{status[key]}</dd></div>
								{/if}
							{/each}
						</dl>
						<p class="hint">{$t('photoMap.statusHint')}</p>
						{#if status.pending || status.failed}
							<button type="button" class="primary" disabled={scanning} onclick={scan}>{$t('photoMap.scan')}</button>
						{/if}
						{#if scanError}<p class="mt-2 text-xs text-rose-600" role="alert">{scanError}</p>{/if}
					{/if}
				</div>
			{/if}

			{#if photos.length === 0}
				<div class="absolute inset-0 z-10 flex items-center justify-center p-6 pointer-events-none">
					<div class="empty pointer-events-auto">
						<svg class="mx-auto w-10 h-10 text-muted-foreground/60" fill="none" stroke="currentColor" viewBox="0 0 24 24" aria-hidden="true"><path stroke-linecap="round" stroke-linejoin="round" stroke-width="1.5" d="M12 21s-7-6.1-7-11a7 7 0 1114 0c0 4.9-7 11-7 11z" /><circle cx="12" cy="10" r="2.5" stroke-width="1.5" /></svg>
						<p class="mt-3 text-base font-semibold text-foreground">{$t('photoMap.emptyTitle')}</p>
						<p class="mt-1.5 text-sm text-muted-foreground">{$t('photoMap.emptyHint')}</p>
						{#if status?.pending}<p class="mt-1.5 text-sm font-medium text-foreground">{$t('photoMap.emptyPending', { count: status.pending })}</p>{/if}
						<ul class="mt-3 space-y-1.5 text-left text-xs text-muted-foreground">
							<li>{$t('photoMap.emptyIos')}</li>
							<li>{$t('photoMap.emptyAndroid')}</li>
						</ul>
					</div>
				</div>
			{:else}
				<div class="filter-slot" bind:clientHeight={filterHeight}>
					<TimeFilter {days} {range} count={shown.length} onchange={changeRange} />
				</div>
			{/if}

			{#if place}
				<div class="panel-slot">
					<PlacePanel photos={place} canZoom={map?.canSeparate(place) ?? false} onopen={(index) => place && (viewer = { photos: place, index })} onzoom={zoomToPlace} onclose={dismiss} />
				</div>
			{/if}
		{/if}
	</main>
</div>

{#if viewer}
	<Lightbox
		items={viewer.photos.map((photo) => ({ src: photo.src, thumb: photo.thumb, title: photo.title, live: photo.live }))}
		bind:index={viewer.index}
		onClose={closeViewer}
		hasInfo
	>
		<svelte:fragment slot="info">
			{#if viewerPhoto}
				<PhotoDetails photo={viewerPhoto} onopen={(day) => goto(`/diary/${day}`)} />
			{/if}
		</svelte:fragment>
	</Lightbox>
{/if}

<style>
	.controls {
		position: absolute;
		top: 12px;
		right: 12px;
		z-index: 11;
		display: flex;
		flex-direction: column;
		gap: 10px;
	}

	.group {
		flex-direction: column;
		overflow: hidden;
		border: 1px solid hsl(var(--border) / 0.7);
		border-radius: 14px;
		background: hsl(var(--card) / 0.92);
		backdrop-filter: blur(12px);
		-webkit-backdrop-filter: blur(12px);
		box-shadow: 0 3px 14px rgb(0 0 0 / 0.12);
	}

	.group:not(:global(.hidden)) {
		display: flex;
	}

	.group button {
		display: flex;
		align-items: center;
		justify-content: center;
		width: 44px;
		height: 44px;
		color: hsl(var(--foreground));
	}

	.group button + button {
		border-top: 1px solid hsl(var(--border) / 0.7);
	}

	.group button:disabled {
		opacity: 0.35;
	}

	.group svg {
		width: 19px;
		height: 19px;
	}

	@media (hover: hover) {
		.group button:hover:not(:disabled),
		.option:hover {
			background: hsl(var(--muted));
		}
	}

	.menu {
		position: absolute;
		top: 12px;
		right: 66px;
		z-index: 12;
		width: min(256px, calc(100% - 78px));
		padding: 12px;
		border: 1px solid hsl(var(--border) / 0.7);
		border-radius: 16px;
		background: hsl(var(--card));
		box-shadow: 0 10px 34px rgb(0 0 0 / 0.18);
	}

	.menu h2 {
		padding: 0 6px 6px;
		color: hsl(var(--muted-foreground));
		font-size: 12px;
		font-weight: 500;
	}

	.option {
		display: flex;
		align-items: center;
		justify-content: space-between;
		gap: 8px;
		width: 100%;
		min-height: 42px;
		padding: 0 10px;
		border-radius: 10px;
		color: hsl(var(--foreground));
		font-size: 14px;
		text-align: left;
	}

	.option[aria-pressed='true'] {
		background: hsl(var(--muted));
		font-weight: 600;
	}

	dl > div {
		display: flex;
		justify-content: space-between;
		gap: 12px;
		padding: 5px 6px;
		font-size: 14px;
	}

	dt {
		color: hsl(var(--foreground));
	}

	dd {
		font-weight: 600;
		font-variant-numeric: tabular-nums;
	}

	.hint {
		padding: 6px 6px 0;
		color: hsl(var(--muted-foreground));
		font-size: 12px;
		line-height: 1.5;
	}

	.primary {
		width: 100%;
		height: 40px;
		margin-top: 10px;
		border-radius: 10px;
		background: hsl(var(--primary));
		color: hsl(var(--primary-foreground));
		font-size: 14px;
		font-weight: 500;
	}

	.primary:disabled {
		opacity: 0.5;
	}

	.notice {
		display: inline-flex;
		align-items: center;
		gap: 8px;
		padding: 7px 14px;
		border: 1px solid hsl(var(--border) / 0.7);
		border-radius: 999px;
		background: hsl(var(--card) / 0.95);
		color: hsl(var(--foreground));
		font-size: 13px;
		box-shadow: 0 3px 14px rgb(0 0 0 / 0.12);
	}

	.spinner {
		flex-shrink: 0;
		width: 14px;
		height: 14px;
		border: 2px solid hsl(var(--muted-foreground) / 0.3);
		border-top-color: hsl(var(--primary));
		border-radius: 999px;
		animation: spin 0.8s linear infinite;
	}

	@keyframes spin {
		to {
			transform: rotate(360deg);
		}
	}

	.empty {
		max-width: 340px;
		padding: 24px;
		border: 1px solid hsl(var(--border) / 0.7);
		border-radius: 20px;
		background: hsl(var(--card) / 0.96);
		box-shadow: 0 10px 34px rgb(0 0 0 / 0.16);
		text-align: center;
	}

	.filter-slot {
		position: absolute;
		z-index: 10;
		right: 10px;
		bottom: max(10px, env(safe-area-inset-bottom));
		left: 10px;
	}

	.panel-slot {
		position: absolute;
		z-index: 20;
		right: 0;
		bottom: 0;
		left: 0;
		display: flex;
		flex-direction: column;
		height: min(56%, 480px);
	}

	.panel-slot > :global(.panel) {
		flex: 1;
		min-height: 0;
		border-radius: 22px 22px 0 0;
	}

	@media (min-width: 640px) {
		.filter-slot {
			right: auto;
			bottom: 20px;
			left: 50%;
			width: min(600px, calc(100% - 40px));
			transform: translateX(-50%);
		}

		.panel-slot {
			top: 12px;
			right: auto;
			bottom: auto;
			left: 12px;
			width: 330px;
			height: auto;
			max-height: calc(100% - 210px);
		}

		.panel-slot > :global(.panel) {
			flex: 0 1 auto;
			border-radius: 18px;
		}
	}
</style>
