<script lang="ts">
	import { onMount } from 'svelte';
	import { goto, replaceState } from '$app/navigation';
	import { page } from '$app/state';
	import { isAuthenticated } from '$lib/api/client';
	import { listCheckins, type CheckinPoint } from '$lib/api/checkins';
	import { fetchPhotoMapStatus, scanPhotoLocations, type PhotoMapStatus } from '$lib/api/photoMap';
	import { t } from '$lib/i18n';
	import PageHeader from '$lib/components/ui/PageHeader.svelte';
	import Lightbox from '$lib/components/ui/Lightbox.svelte';
	import PhotoMap, { type MapView } from '$lib/components/map/PhotoMap.svelte';
	import TimeFilter from '$lib/components/map/TimeFilter.svelte';
	import PlacePanel from '$lib/components/map/PlacePanel.svelte';
	import PhotoDetails from '$lib/components/map/PhotoDetails.svelte';
	import CheckinCard from '$lib/components/checkin/CheckinCard.svelte';
	import CheckinSheet from '$lib/components/checkin/CheckinSheet.svelte';
	import { BASE_MAPS, nextBase, storeBase, storedBase, type BaseMapId } from '$lib/components/map/tiles';
	import { ALL_TIME, inRange, type TimeRange } from '$lib/components/map/timeline';
	import { toMapSpot, type MapCheckin, type MapPhoto, type MapSpot } from '$lib/components/map/photos';

	/** View and time range, to come back to from a diary entry. */
	const VIEW_KEY = 'photoMapView';
	const POLL_MS = 2500;
	/** How close the map opens on a photo or check-in it was linked to with. */
	const FOCUS_ZOOM = 16;

	/** Check-ins and located photos, newest first. */
	let spots = $state.raw<MapSpot[]>([]);
	let status = $state.raw<PhotoMapStatus | null>(null);
	let phase = $state<'loading' | 'ready' | 'error'>('loading');
	let error = $state('');

	let range = $state.raw<TimeRange>(ALL_TIME);
	let base = $state<BaseMapId>('osm');
	let initialView = $state.raw<MapView | null>(null);
	let view = $state.raw<MapView | null>(null);

	let map = $state<PhotoMap | undefined>();
	let filterHeight = $state(0);
	let place = $state.raw<MapSpot[] | null>(null);
	/** The check-in shown in detail. */
	let opened = $state.raw<MapCheckin | null>(null);
	/** Checking in (null), or changing a check-in. */
	let sheet = $state.raw<{ checkin: MapCheckin | null } | null>(null);
	let toast = $state('');
	let toastTimer: ReturnType<typeof setTimeout> | undefined;
	let focused = $state<string | null>(null);
	let viewer = $state<{ photos: MapPhoto[]; index: number } | null>(null);
	let menu = $state<'base' | 'status' | null>(null);
	let tilesFailing = $state(false);
	/** The person picked the base map; it is then never switched for them. */
	let baseChosen = false;
	let scanError = $state('');

	const shown = $derived(spots.filter((spot) => inRange(spot.day, range)));
	const days = $derived(spots.map((spot) => spot.day));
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
		({ id: base, chosen: baseChosen } = storedBase());
		try {
			const saved = JSON.parse(sessionStorage.getItem(VIEW_KEY) ?? 'null');
			if ([saved?.view?.lat, saved?.view?.lng, saved?.view?.zoom].every(Number.isFinite)) initialView = saved.view;
			if (typeof saved?.range?.from === 'string' && typeof saved?.range?.to === 'string') range = saved.range;
		} catch {
			// Unreadable state is as good as none.
		}
	}

	async function load() {
		try {
			const [points, current] = await Promise.all([listCheckins(), fetchPhotoMapStatus()]);
			spots = points.map(toMapSpot);
			status = current;
			if (phase !== 'ready') focusLinked();
			phase = 'ready';
		} catch (reason) {
			// A refresh that fails leaves what is on screen alone.
			if (phase === 'ready') return;
			error = reason instanceof Error ? reason.message : '';
			phase = 'error';
		}
	}

	/**
	 * Links from elsewhere: /map?photo=<id> (library) and ?checkin=<id> open
	 * on that spot (&at=<lat>,<lng> says where it was, in case a check-in is
	 * gone or was imported under another ID, or photos are no check-ins), ?day=<date> (diary) on everything of that day.
	 */
	function focusLinked() {
		const params = page.url.searchParams;
		const day = params.get('day');
		if (day && /^\d{4}-\d\d-\d\d$/.test(day)) {
			range = { from: day, to: day };
			initialView = null;
			return;
		}
		const id = params.get('photo') ?? params.get('checkin');
		const at = params.get('at')?.split(',').map(Number) ?? [];
		const [lat, lng] = at;
		const located = at.length === 2 && at.every(Number.isFinite) && Math.abs(lat) <= 90 && Math.abs(lng) <= 180;
		const spot =
			spots.find((candidate) => candidate.id === id) ??
			(located && !params.has('photo') && spots.find((candidate) => candidate.kind === 'checkin' && Math.abs(candidate.lat - lat) < 1e-5 && Math.abs(candidate.lng - lng) < 1e-5));
		if (!spot) {
			if (!located) return;
			initialView = { lat, lng, zoom: FOCUS_ZOOM };
			say($t(params.has('photo') ? 'photoMap.notCheckin' : 'checkin.gone'));
			return;
		}
		initialView = { lat: spot.lat, lng: spot.lng, zoom: FOCUS_ZOOM };
		reveal(spot);
	}

	function reveal(spot: MapSpot) {
		// It may be outside the time range used last.
		if (!inRange(spot.day, range)) range = ALL_TIME;
		focused = spot.id;
		if (spot.kind === 'checkin') opened = spot;
	}

	async function poll() {
		if (phase !== 'ready' || document.hidden) return;
		// Photos wait to be read, or are being read: watch the progress.
		if (!status?.running && !(status?.pending && status.auto_scan)) return;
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
		opened = null;
		focused = null;
		if (!done) return;
		remember();
		// Take the user to the photos when none of them is in view.
		requestAnimationFrame(() => {
			if (map && shown.length > 0 && !map.anyVisible()) map.fit();
		});
	}

	function select(group: MapSpot[]) {
		const [first] = group;
		menu = null;
		opened = null;
		focused = first.id;
		place = group.length > 1 ? group : null;
		if (place) return;
		if (first.kind === 'checkin') opened = first;
		else viewer = { photos: [first], index: 0 };
	}

	/** Back to the group the check-in was picked from, if any. */
	function closeCheckin() {
		opened = null;
		if (!place) focused = null;
	}

	async function onSaved(saved: CheckinPoint) {
		const isNew = !sheet?.checkin;
		sheet = null;
		place = null;
		const spot = toMapSpot(saved);
		// Shown right away, wherever it now belongs in the order.
		spots = [spot, ...spots.filter((candidate) => candidate.id !== spot.id)].sort((a, b) => (a.day < b.day ? 1 : a.day > b.day ? -1 : 0));
		reveal(spot);
		map?.show(spot);
		if (isNew) {
			say($t('checkin.saved'));
		}
		await load();
	}

	function say(message: string) {
		toast = message;
		clearTimeout(toastTimer);
		toastTimer = setTimeout(() => (toast = ''), 2500);
	}

	function onDeleted() {
		const id = opened?.id;
		spots = spots.filter((spot) => spot.id !== id);
		dismiss();
	}

	function dismiss() {
		menu = null;
		place = null;
		opened = null;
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
		storeBase(id);
	}

	/** Some networks cannot reach a map service: move on to the next by itself, once. */
	function onTiles(failing: boolean) {
		const next = nextBase(base);
		if (failing && !baseChosen && next) base = next;
		else tilesFailing = failing;
	}

	function onMove(next: MapView) {
		view = next;
		remember();
		// The link has done its job; reloading should keep the current view.
		if (page.url.search) replaceState('/map', page.state);
	}

	function onKeydown(event: KeyboardEvent) {
		if (event.key !== 'Escape' || viewer || sheet) return;
		if (menu) menu = null;
		else if (opened) closeCheckin();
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
		return () => {
			clearInterval(timer);
			clearTimeout(toastTimer);
		};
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
				spots={shown}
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
				{#if toast}<div class="notice" role="status">{toast}</div>{/if}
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
									<div><dt>{$t(key === 'located' && !status.checkins ? 'photoMap.settings.located' : `photoMap.${key}`)}</dt><dd>{status[key]}</dd></div>
								{/if}
							{/each}
						</dl>
						<p class="hint">{$t(status.auto_scan ? 'photoMap.statusHint' : 'photoMap.statusHintManual')}</p>
						{#if !status.checkins}<p class="hint">{$t('photoMap.checkinsOffHint')}</p>{/if}
						<p class="hint"><a class="underline hover:text-foreground" href="/settings#image-upload">{$t('photoMap.openSettings')}</a></p>
						{#if status.pending || status.failed}
							<button type="button" class="primary" disabled={scanning} onclick={scan}>{$t('photoMap.scan')}</button>
						{/if}
						{#if scanError}<p class="mt-2 text-xs text-rose-600" role="alert">{scanError}</p>{/if}
					{/if}
				</div>
			{/if}

			{#if spots.length === 0}
				<div class="absolute inset-0 z-10 flex items-center justify-center p-6 pointer-events-none">
					<div class="empty pointer-events-auto">
						<svg class="mx-auto w-10 h-10 text-muted-foreground/60" fill="none" stroke="currentColor" viewBox="0 0 24 24" aria-hidden="true"><path stroke-linecap="round" stroke-linejoin="round" stroke-width="1.5" d="M12 21s-7-6.1-7-11a7 7 0 1114 0c0 4.9-7 11-7 11z" /><circle cx="12" cy="10" r="2.5" stroke-width="1.5" /></svg>
						<p class="mt-3 text-base font-semibold text-foreground">{$t('photoMap.emptyTitle')}</p>
						<p class="mt-1.5 text-sm text-muted-foreground">{$t(status?.checkins === false ? 'photoMap.emptyHintManual' : 'photoMap.emptyHint')}</p>
						{#if status?.checkins === false}
							<a class="mt-3 inline-block text-sm text-primary hover:underline" href="/settings#image-upload">{$t('photoMap.openSettings')}</a>
						{:else}
							{#if status?.pending}
								<p class="mt-1.5 text-sm font-medium text-foreground">{status.auto_scan || scanning ? $t('photoMap.emptyPending', { count: status.pending }) : $t('photoMap.settings.waiting', { count: status.pending })}</p>
							{/if}
							<ul class="mt-3 space-y-1.5 text-left text-xs text-muted-foreground">
								<li>{$t('photoMap.emptyIos')}</li>
								<li>{$t('photoMap.emptyAndroid')}</li>
							</ul>
						{/if}
					</div>
				</div>
			{:else}
				<div class="filter-slot" bind:clientHeight={filterHeight}>
					<TimeFilter {days} {range} count={shown.length} onchange={changeRange} />
				</div>
			{/if}

			<button type="button" class="checkin-button" style="--above: {spots.length ? filterHeight : 0}px" onclick={() => (sheet = { checkin: null })}>
				<svg fill="none" stroke="currentColor" viewBox="0 0 24 24" aria-hidden="true"><path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M12 21s-7-6.1-7-11a7 7 0 1114 0c0 4.9-7 11-7 11z" /><path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M9 10.2l2.2 2.2L15 8.4" /></svg>
				{$t('checkin.action')}
			</button>

			{#if opened}
				<div class="panel-slot fitted">
					<CheckinCard checkin={opened} onopen={(day) => goto(`/diary/${day}`)} onedit={() => (sheet = { checkin: opened })} ondeleted={onDeleted} onclose={closeCheckin} />
				</div>
			{:else if place}
				<div class="panel-slot">
					<PlacePanel spots={place} canZoom={map?.canSeparate(place) ?? false} onopen={(photos, index) => (viewer = { photos, index })} oncheckin={(checkin) => (opened = checkin)} onzoom={zoomToPlace} onclose={dismiss} />
				</div>
			{/if}
		{/if}
	</main>
</div>

{#if sheet}
	<CheckinSheet checkin={sheet.checkin} view={view ?? initialView} onclose={() => (sheet = null)} onsaved={onSaved} />
{/if}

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

	.checkin-button {
		position: absolute;
		z-index: 11;
		right: 14px;
		bottom: calc(max(10px, env(safe-area-inset-bottom)) + var(--above) + 12px);
		display: inline-flex;
		align-items: center;
		gap: 7px;
		height: 48px;
		padding: 0 20px 0 16px;
		border-radius: 999px;
		background: linear-gradient(135deg, hsl(24 78% 56%), hsl(14 70% 47%));
		color: #fff;
		font-size: 15px;
		font-weight: 600;
		box-shadow: 0 6px 20px hsl(16 70% 35% / 0.4);
		transition: transform 0.15s ease;
	}

	.checkin-button:active {
		transform: scale(0.96);
	}

	.checkin-button:focus-visible {
		outline: 3px solid hsl(var(--ring));
		outline-offset: 2px;
	}

	.checkin-button svg {
		width: 21px;
		height: 21px;
	}

	/* Beside the time filter once there is room. */
	@media (min-width: 960px) {
		.checkin-button {
			right: 20px;
			bottom: 40px;
		}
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

	.panel-slot.fitted {
		height: auto;
		max-height: 70%;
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

		.panel-slot.fitted {
			max-height: calc(100% - 24px);
		}

		.panel-slot > :global(.panel) {
			flex: 0 1 auto;
			border-radius: 18px;
		}
	}
</style>
