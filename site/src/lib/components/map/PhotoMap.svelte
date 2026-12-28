<script lang="ts">
	import { onMount, untrack } from 'svelte';
	import type * as Leaflet from 'leaflet';
	import Supercluster from 'supercluster';
	import 'leaflet/dist/leaflet.css';
	import { getIntlLocale, t } from '$lib/i18n';
	import { baseMap, gcj02ToWgs84, wgs84ToGcj02, type BaseMapId } from './tiles';
	import { formatDay, type MapPhoto } from './photos';

	/** A map section; its center is in WGS84 whatever the base map uses. */
	export interface MapView {
		lat: number;
		lng: number;
		zoom: number;
	}

	let {
		photos,
		base,
		selected = null,
		initialView = null,
		inset,
		onselect,
		onmove,
		ontap,
		ontileerror
	}: {
		/** Newest first; the first photo of a group is its cover. */
		photos: MapPhoto[];
		base: BaseMapId;
		/** A photo whose pin, or the group it is in, stands out. */
		selected?: string | null;
		initialView?: MapView | null;
		/** Pixels covered by controls floating over the map. */
		inset: { top: number; bottom: number; right: number };
		/** A photo, or a group of photos too close to tell apart, was picked. */
		onselect: (photos: MapPhoto[]) => void;
		onmove?: (view: MapView) => void;
		ontap?: () => void;
		/** No tile of the base map could be loaded (true), or one was (false). */
		ontileerror?: (failing: boolean) => void;
	} = $props();

	type Point = { index: number };
	type Cover = { cover: number };

	const MAX_ZOOM = 18;
	/** Base maps that are blocked rarely fail outright; they just stay silent. */
	const TILE_PATIENCE_MS = 8000;

	let container: HTMLDivElement;
	let L: typeof Leaflet | undefined;
	let map: Leaflet.Map | undefined = $state.raw();
	let tiles: Leaflet.TileLayer | undefined;
	let index: Supercluster<Point, Cover> | undefined;
	// Markers on the map by cover photo, so that moving or filtering reuses
	// them instead of flashing every picture.
	const markers = new Map<string, { marker: Leaflet.Marker; element: HTMLElement; count: number; pick: () => void; members: () => MapPhoto[] }>();

	const source = $derived(baseMap(base));

	function place({ lat, lng }: { lat: number; lng: number }): [number, number] {
		return source.gcj02 ? wgs84ToGcj02(lat, lng) : [lat, lng];
	}

	function rebuild() {
		index = new Supercluster<Point, Cover>({
			radius: 68,
			extent: 256,
			// Group at every zoom: photos taken on the same spot never separate.
			maxZoom: MAX_ZOOM,
			map: ({ index }) => ({ cover: index }),
			reduce: (into, other) => {
				into.cover = Math.min(into.cover, other.cover);
			}
		});
		index.load(
			photos.map((photo, i) => {
				const [lat, lng] = place(photo);
				return { type: 'Feature', properties: { index: i }, geometry: { type: 'Point', coordinates: [lng, lat] } };
			})
		);
	}

	function createElement(photo: MapPhoto): HTMLElement {
		const element = document.createElement('div');
		element.className = 'photo-pin';
		const img = document.createElement('img');
		img.alt = '';
		img.draggable = false;
		img.decoding = 'async';
		img.onload = () => element.classList.add('loaded');
		img.onerror = () => {
			img.onerror = null;
			img.src = photo.src;
		};
		img.src = photo.thumb;
		const frame = document.createElement('span');
		frame.className = 'photo-pin-frame';
		frame.append(img);
		element.append(frame);
		return element;
	}

	function setCount(element: HTMLElement, count: number) {
		let badge = element.querySelector<HTMLElement>('.photo-pin-count');
		if (count < 2) {
			badge?.remove();
		} else {
			if (!badge) {
				badge = document.createElement('span');
				badge.className = 'photo-pin-count';
				element.append(badge);
			}
			badge.textContent = count > 999 ? '999+' : count.toLocaleString(getIntlLocale());
		}
		element.classList.toggle('stacked', count > 1);
	}

	/** Shows the groups in (and just outside) view, touching only what changed. */
	function draw() {
		if (!map || !L || !index) return;
		const bounds = map.getBounds().pad(0.25);
		const keep = new Set<string>();
		const clusters = index.getClusters(
			[Math.max(bounds.getWest(), -180), Math.max(bounds.getSouth(), -85), Math.min(bounds.getEast(), 180), Math.min(bounds.getNorth(), 85)],
			Math.round(map.getZoom())
		);
		for (const feature of clusters) {
			const properties = feature.properties;
			const grouped = 'cluster' in properties;
			const cover = photos[grouped ? properties.cover : properties.index];
			const count = grouped ? properties.point_count : 1;
			const [lng, lat] = feature.geometry.coordinates;
			const members = () =>
				grouped
					? index!
							.getLeaves(properties.cluster_id, Infinity)
							.map((leaf) => leaf.properties.index)
							.sort((a, b) => a - b)
							.map((i) => photos[i])
					: [cover];
			const pick = () => onselect(members());
			keep.add(cover.id);
			let entry = markers.get(cover.id);
			if (!entry) {
				const element = createElement(cover);
				const marker = L.marker([lat, lng], {
					icon: L.divIcon({ html: element, className: 'photo-pin-anchor', iconSize: [56, 64], iconAnchor: [28, 64] }),
					riseOnHover: true
				}).addTo(map);
				entry = { marker, element, count: 0, pick, members };
				const created = entry;
				marker.on('click', () => created.pick());
				// Leaflet reports Enter as keypress only; Space is expected as well.
				marker.getElement()?.addEventListener('keydown', (event) => {
					if (event.key !== ' ' && event.key !== 'Enter') return;
					event.preventDefault();
					created.pick();
				});
				markers.set(cover.id, entry);
			} else if (!entry.marker.getLatLng().equals([lat, lng])) {
				entry.marker.setLatLng([lat, lng]);
			}
			entry.pick = pick;
			entry.members = members;
			if (entry.count !== count) {
				entry.count = count;
				setCount(entry.element, count);
				entry.marker
					.getElement()
					?.setAttribute('aria-label', count > 1 ? $t('photoMap.pinMany', { count, date: formatDay(cover.day) }) : $t('photoMap.pinOne', { date: formatDay(cover.day) }));
			}
		}
		for (const [id, entry] of markers) {
			if (keep.has(id)) continue;
			entry.marker.remove();
			markers.delete(id);
		}
		highlight();
	}

	function highlight() {
		for (const entry of markers.values()) {
			entry.element.classList.toggle('selected', !!selected && entry.members().some((photo) => photo.id === selected));
		}
	}

	/** Moves the map so that the given photos (all by default) are in view. */
	export function fit(target: MapPhoto[] = photos, animate = true) {
		if (!map || !L || target.length === 0) return;
		map.fitBounds(L.latLngBounds(target.map(place)), {
			paddingTopLeft: [44, inset.top + 72],
			paddingBottomRight: [44 + inset.right, inset.bottom + 24],
			maxZoom: target === photos ? 14 : MAX_ZOOM,
			animate
		});
	}

	/** Whether any photo is in view right now. */
	export function anyVisible(): boolean {
		if (!map) return false;
		const bounds = map.getBounds();
		return photos.some((photo) => bounds.contains(place(photo)));
	}

	/** Whether zooming in would tell the given photos apart. */
	export function canSeparate(target: MapPhoto[]): boolean {
		if (!map || !L || target.length < 2 || map.getZoom() >= MAX_ZOOM) return false;
		const bounds = L.latLngBounds(target.map(place));
		const size = map.project(bounds.getSouthEast(), MAX_ZOOM).subtract(map.project(bounds.getNorthWest(), MAX_ZOOM));
		return Math.max(size.x, size.y) > 68;
	}

	export function zoomBy(delta: number) {
		map?.setZoom(map.getZoom() + delta);
	}

	onMount(() => {
		let gone = false;
		let observer: ResizeObserver | undefined;
		void import('leaflet').then((module) => {
			if (gone) return;
			L = (module as unknown as { default?: typeof Leaflet }).default ?? module;
			const created = L.map(container, {
				zoomControl: false,
				attributionControl: false,
				// The lowest zoom at which the world still fills a phone's height.
				minZoom: 1.75,
				zoomSnap: 0.25,
				maxZoom: MAX_ZOOM,
				worldCopyJump: true,
				maxBounds: [
					[-85, -Infinity],
					[85, Infinity]
				],
				maxBoundsViscosity: 1
			});
			L.control.attribution({ position: container.clientWidth < 640 ? 'topleft' : 'bottomright', prefix: false }).addTo(created);
			if (initialView) created.setView(place(initialView), initialView.zoom, { animate: false });
			else created.setView([30, 105], 3, { animate: false });
			created.on('moveend', () => {
				draw();
				const center = created.getCenter().wrap();
				const [lat, lng] = source.gcj02 ? gcj02ToWgs84(center.lat, center.lng) : [center.lat, center.lng];
				onmove?.({ lat, lng, zoom: created.getZoom() });
			});
			created.on('click', () => ontap?.());
			observer = new ResizeObserver(() => created.invalidateSize());
			observer.observe(container);
			map = created;
		});
		return () => {
			gone = true;
			observer?.disconnect();
			markers.clear();
			map?.remove();
			map = undefined;
		};
	});

	// Base map
	let drawnIn: boolean | undefined;
	$effect(() => {
		if (!map || !L) return;
		// Keep the same place in the middle when the coordinates shift.
		const shifted = !!source.gcj02;
		if (drawnIn !== undefined && drawnIn !== shifted) {
			const { lat, lng } = map.getCenter();
			map.setView(shifted ? wgs84ToGcj02(lat, lng) : gcj02ToWgs84(lat, lng), map.getZoom(), { animate: false });
		}
		drawnIn = shifted;
		let loaded = false;
		let reported = false;
		let errors = 0;
		const fail = () => {
			if (loaded || reported) return;
			reported = true;
			ontileerror?.(true);
		};
		const layer = L.tileLayer(source.url, {
			subdomains: source.subdomains,
			maxZoom: MAX_ZOOM,
			maxNativeZoom: source.maxZoom,
			attribution: source.attribution
		});
		layer.on('tileload', () => {
			if (!loaded) ontileerror?.(false);
			loaded = true;
		});
		layer.on('tileerror', () => {
			if (++errors >= 4) fail();
		});
		const patience = setTimeout(fail, TILE_PATIENCE_MS);
		layer.addTo(map);
		tiles?.remove();
		tiles = layer;
		return () => clearTimeout(patience);
	});

	let settled = false;
	// Photos (or the coordinates they are drawn in) changed
	$effect(() => {
		void photos;
		void source;
		if (!map) return;
		untrack(() => {
			rebuild();
			draw();
			// Open on the photos, also when the first ones turn up later.
			if (!settled && photos.length > 0) {
				settled = true;
				if (!initialView) fit(photos, false);
			}
		});
	});

	$effect(() => {
		void selected;
		highlight();
	});
</script>

<div bind:this={container} class="photo-map" role="application" aria-label={$t('photoMap.title')}></div>

<style>
	.photo-map {
		position: absolute;
		inset: 0;
		/* Leaflet's own z-indexes stay inside the map. */
		isolation: isolate;
		background: hsl(var(--muted));
		font-family: inherit;
		-webkit-tap-highlight-color: transparent;
	}

	/* A little calmer, so that the photos stand out. */
	.photo-map :global(.leaflet-tile-pane) {
		filter: saturate(0.72) brightness(1.03);
	}

	/* Overlap tiles slightly: between whole zoom levels gaps would show. */
	.photo-map :global(img.leaflet-tile) {
		width: 257px !important;
		height: 257px !important;
		/* Leaflet adds overlapping tiles up, which would draw bright lines. */
		mix-blend-mode: normal !important;
	}

	:global(.dark) .photo-map :global(.leaflet-tile-pane) {
		filter: invert(1) hue-rotate(180deg) brightness(0.95) contrast(0.88) saturate(0.7);
	}

	.photo-map :global(.leaflet-control-attribution) {
		margin: 6px;
		padding: 1px 6px;
		border-radius: 6px;
		background: hsl(var(--card) / 0.7);
		color: hsl(var(--muted-foreground));
		font-size: 10px;
		line-height: 1.5;
	}

	.photo-map :global(.leaflet-control-attribution a) {
		color: inherit;
	}

	.photo-map :global(.photo-pin-anchor) {
		outline: none;
	}

	.photo-map :global(.photo-pin) {
		position: relative;
		width: 56px;
		height: 56px;
		cursor: pointer;
		transform-origin: 50% 100%;
		transition: transform 0.18s cubic-bezier(0.3, 1.4, 0.5, 1);
		animation: pin-in 0.22s ease-out;
	}

	/* The tip pointing at the exact spot. */
	.photo-map :global(.photo-pin::after) {
		content: '';
		position: absolute;
		left: 50%;
		bottom: -4px;
		width: 12px;
		height: 12px;
		margin-left: -6px;
		border-radius: 0 0 3px 0;
		background: #fff;
		transform: rotate(45deg);
		box-shadow: 3px 3px 5px rgb(0 0 0 / 0.12);
	}

	.photo-map :global(.photo-pin-frame) {
		position: absolute;
		inset: 0;
		z-index: 1;
		overflow: hidden;
		border: 3px solid #fff;
		border-radius: 14px;
		background: hsl(var(--muted));
		box-shadow: 0 3px 12px rgb(0 0 0 / 0.28);
	}

	/* A second picture peeking out from behind a group. */
	.photo-map :global(.photo-pin.stacked::before) {
		content: '';
		position: absolute;
		inset: 0;
		border: 1px solid rgb(0 0 0 / 0.08);
		border-radius: 14px;
		background: #fff;
		box-shadow: 0 2px 8px rgb(0 0 0 / 0.2);
		transform: rotate(7deg);
	}

	.photo-map :global(.photo-pin img) {
		width: 100%;
		height: 100%;
		object-fit: cover;
		opacity: 0;
		transition: opacity 0.2s ease;
	}

	.photo-map :global(.photo-pin.loaded img) {
		opacity: 1;
	}

	.photo-map :global(.photo-pin-count) {
		position: absolute;
		top: -8px;
		right: -8px;
		z-index: 2;
		min-width: 22px;
		height: 22px;
		padding: 0 6px;
		border: 2px solid #fff;
		border-radius: 999px;
		background: hsl(25 45% 30%);
		color: #fff;
		font-size: 11px;
		font-weight: 600;
		line-height: 18px;
		text-align: center;
		font-variant-numeric: tabular-nums;
	}

	.photo-map :global(.photo-pin.selected) {
		transform: scale(1.14);
	}

	.photo-map :global(.photo-pin.selected .photo-pin-frame),
	.photo-map :global(.photo-pin-anchor:focus-visible .photo-pin-frame) {
		box-shadow:
			0 0 0 3px hsl(30 60% 50%),
			0 6px 18px rgb(0 0 0 / 0.35);
	}

	@media (hover: hover) {
		.photo-map :global(.photo-pin:hover) {
			transform: scale(1.08);
		}
	}

	@keyframes -global-pin-in {
		from {
			opacity: 0;
			transform: scale(0.7);
		}
	}

	@media (prefers-reduced-motion: reduce) {
		.photo-map :global(.photo-pin) {
			animation: none;
			transition: none;
		}
	}
</style>
