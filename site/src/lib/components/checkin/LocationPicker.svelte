<script lang="ts">
	import { onMount } from 'svelte';
	import type * as Leaflet from 'leaflet';
	import 'leaflet/dist/leaflet.css';
	import '$lib/components/map/base.css';
	import { t } from '$lib/i18n';
	import { mountBase } from '$lib/components/map/baseLayer';
	import { baseMap, gcj02ToWgs84, nextBase, storedBase, wgs84ToGcj02 } from '$lib/components/map/tiles';
	import type { MapView } from '$lib/components/map/PhotoMap.svelte';

	/**
	 * A map that moves under a pin fixed in its middle: precise with a thumb
	 * and a mouse alike. Tapping a spot brings it under the pin.
	 */
	let {
		view,
		placed,
		onpick
	}: {
		/** Where the map opens (WGS84). */
		view: MapView;
		/** Whether the pin stands for a chosen place yet. */
		placed: boolean;
		onpick: (place: { lat: number; lng: number }) => void;
	} = $props();

	const MAX_ZOOM = 18;

	let container: HTMLDivElement;
	let L: typeof Leaflet | undefined;
	let map: Leaflet.Map | undefined = $state.raw();
	let layer: Leaflet.TileLayer | undefined;
	let moving = $state(false);
	// The person moved the map. Until then its middle means nothing, and a
	// position from the browser must not be rounded to a pixel.
	let picking = false;
	/** The place under the pin, in WGS84 whatever the base map uses. */
	let center = { lat: 0, lng: 0 };
	/** The zoom asked for by moveTo before the map was there. */
	let pendingZoom = 0;

	const stored = storedBase();
	let base = $state(stored.id);
	const source = $derived(baseMap(base));

	const place = ({ lat, lng }: { lat: number; lng: number }): [number, number] => (source.gcj02 ? wgs84ToGcj02(lat, lng) : [lat, lng]);

	/** Puts a place under the pin without reporting it back. */
	export function moveTo(next: { lat: number; lng: number }, zoom = 16) {
		picking = false;
		center = { lat: next.lat, lng: next.lng };
		if (map) map.setView(place(next), Math.max(zoom, map.getZoom()));
		else pendingZoom = zoom;
	}

	onMount(() => {
		let gone = false;
		let observer: ResizeObserver | undefined;
		if (!pendingZoom) center = { lat: view.lat, lng: view.lng };
		void import('leaflet').then((module) => {
			if (gone) return;
			L = (module as unknown as { default?: typeof Leaflet }).default ?? module;
			const created = L.map(container, {
				zoomControl: false,
				attributionControl: false,
				minZoom: 2,
				maxZoom: MAX_ZOOM,
				worldCopyJump: true,
				// Zooming must not move the place away from under the pin.
				scrollWheelZoom: 'center',
				touchZoom: 'center',
				doubleClickZoom: false
			});
			L.control.attribution({ position: 'bottomleft', prefix: false }).addTo(created);
			created.setView(place(center), Math.max(view.zoom, pendingZoom), { animate: false });
			created.on('dragstart', () => {
				picking = true;
				moving = true;
			});
			created.on('click', (event) => {
				picking = true;
				created.panTo(event.latlng);
			});
			created.on('moveend', () => {
				moving = false;
				if (!picking) return;
				const { lat, lng } = created.getCenter().wrap();
				const [wLat, wLng] = source.gcj02 ? gcj02ToWgs84(lat, lng) : [lat, lng];
				center = { lat: wLat, lng: wLng };
				onpick(center);
			});
			container.addEventListener('keydown', (event) => {
				if (event.key.startsWith('Arrow')) picking = true;
			}, true);
			observer = new ResizeObserver(() => created.invalidateSize({ pan: false }));
			observer.observe(container);
			map = created;
		});
		return () => {
			gone = true;
			observer?.disconnect();
			map?.remove();
			map = undefined;
		};
	});

	$effect(() => {
		if (!map || !L) return;
		const wasPicking = picking;
		picking = false;
		map.setView(place(center), map.getZoom(), { animate: false });
		picking = wasPicking;
		const current = base;
		const mounted = mountBase(L, map, source, MAX_ZOOM, (failing) => {
			const next = nextBase(current);
			if (failing && !stored.chosen && next) base = next;
		});
		layer?.remove();
		layer = mounted.layer;
		return mounted.stop;
	});
</script>

<div class="picker">
	<div bind:this={container} class="map base-map" role="application" aria-label={$t('checkin.pickHint')}></div>
	<div class="pin" class:placed class:moving aria-hidden="true">
		<span class="drop"><svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="3"><path stroke-linecap="round" stroke-linejoin="round" d="M6 12.5l4 4 8-9" /></svg></span>
		<span class="shadow"></span>
	</div>
	<div class="zoom">
		<button type="button" aria-label={$t('photoMap.zoomIn')} onclick={() => map?.zoomIn()}>+</button>
		<button type="button" aria-label={$t('photoMap.zoomOut')} onclick={() => map?.zoomOut()}>−</button>
	</div>
</div>

<style>
	.picker {
		position: relative;
		height: 100%;
		overflow: hidden;
		isolation: isolate;
	}

	.map {
		position: absolute;
		inset: 0;
		z-index: 0;
	}

	.pin {
		position: absolute;
		top: 50%;
		left: 50%;
		z-index: 1;
		pointer-events: none;
		color: #fff;
	}

	.drop {
		position: absolute;
		bottom: 8px;
		left: -21px;
		display: flex;
		align-items: center;
		justify-content: center;
		width: 42px;
		height: 42px;
		border: 3px solid #fff;
		border-radius: 50% 50% 4px 50%;
		background: hsl(30 10% 55%);
		transform: rotate(45deg);
		box-shadow: 4px 4px 12px rgb(0 0 0 / 0.28);
		transition:
			bottom 0.18s cubic-bezier(0.3, 1.4, 0.5, 1),
			background-color 0.2s ease;
	}

	.placed .drop {
		background: hsl(20 74% 53%);
	}

	.moving .drop {
		bottom: 18px;
	}

	.drop svg {
		width: 21px;
		height: 21px;
		transform: rotate(-45deg);
	}

	.shadow {
		position: absolute;
		top: -3px;
		left: -5px;
		width: 10px;
		height: 6px;
		border-radius: 50%;
		background: rgb(0 0 0 / 0.35);
	}

	.zoom {
		position: absolute;
		top: 10px;
		right: 10px;
		z-index: 1;
		display: flex;
		flex-direction: column;
		overflow: hidden;
		border-radius: 10px;
		background: hsl(var(--card) / 0.94);
		box-shadow: 0 2px 8px rgb(0 0 0 / 0.16);
	}

	.zoom button {
		width: 34px;
		height: 34px;
		color: hsl(var(--foreground));
		font-size: 18px;
		line-height: 1;
	}

	.zoom button:hover {
		background: hsl(var(--muted));
	}

	@media (prefers-reduced-motion: reduce) {
		.drop {
			transition: none;
		}
	}
</style>
