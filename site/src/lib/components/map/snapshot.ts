import './base.css';
import './snapshot.css';
import { baseMap, nextBase, storedBase, wgs84ToGcj02, type BaseMapId } from './tiles';

/**
 * A still picture of the map around a place, put together from the base map's
 * tiles. Much lighter than a live map, so an entry can hold many of them.
 */

export interface Place {
	/** WGS84 degrees. */
	lat: number;
	lng: number;
}

const TILE = 256;
const ZOOM = 15;
/** Web Mercator ends here. */
const MAX_LAT = 85.0511;
/** Base maps that are blocked rarely fail outright; they just stay silent. */
const PATIENCE_MS = 8000;

/** The base map that took over on this visit from the one that did not load. */
let fallback: BaseMapId | undefined;

const PIN = '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="3" aria-hidden="true"><path stroke-linecap="round" stroke-linejoin="round" d="M6 12.5l4 4 8-9"/></svg>';

function currentBase(): BaseMapId {
	const stored = storedBase();
	return stored.chosen ? stored.id : (fallback ?? stored.id);
}

/**
 * Draws the map around place into node, which needs a size of its own, and
 * keeps it filled when that changes. Nothing is requested before node comes
 * near the screen. Returns what stops it.
 */
export function drawSnapshot(node: HTMLElement, place: Place): () => void {
	node.classList.add('map-snapshot');
	const layer = document.createElement('span');
	layer.className = 'map-snapshot-tiles';
	const pin = document.createElement('span');
	pin.className = 'map-snapshot-pin';
	pin.innerHTML = PIN;
	const credit = document.createElement('span');
	credit.className = 'map-snapshot-credit';
	node.append(layer, pin, credit);

	let base = currentBase();
	let tiles = new Map<string, HTMLImageElement>();
	let visible = false;
	let loaded = false;
	let patience: ReturnType<typeof setTimeout> | undefined;

	function start() {
		clearTimeout(patience);
		for (const tile of tiles.values()) tile.onload = tile.onerror = null;
		tiles = new Map();
		layer.replaceChildren();
		loaded = false;
		base = currentBase();
		credit.innerHTML = baseMap(base).attribution.replace(/<[^>]*>/g, '');
		credit.hidden = true;
		fill();
		patience = setTimeout(giveUp, PATIENCE_MS);
	}

	/** Moves on to the next base map, or leaves the pin on a plain ground. */
	function giveUp() {
		clearTimeout(patience);
		// Offline no other map does better; 'online' starts over.
		if (loaded || !navigator.onLine || storedBase().chosen) return;
		// Another picture may have found out before.
		if (currentBase() === base) {
			const next = nextBase(base);
			if (!next) return;
			fallback = next;
		}
		start();
	}

	/** Adds the tiles that are missing at the node's size. */
	function fill() {
		const { clientWidth: width, clientHeight: height } = node;
		if (!visible || !width || !height) return;
		const source = baseMap(base);
		const [lat, lng] = source.gcj02 ? wgs84ToGcj02(place.lat, place.lng) : [place.lat, place.lng];
		const count = 2 ** ZOOM;
		const sine = Math.sin((Math.max(-MAX_LAT, Math.min(MAX_LAT, lat)) * Math.PI) / 180);
		const centerX = Math.round(((lng + 180) / 360) * count * TILE);
		const centerY = Math.round((0.5 - Math.log((1 + sine) / (1 - sine)) / (4 * Math.PI)) * count * TILE);

		for (let y = Math.floor((centerY - height / 2) / TILE); y * TILE < centerY + height / 2; y++) {
			if (y < 0 || y >= count) continue;
			for (let x = Math.floor((centerX - width / 2) / TILE); x * TILE < centerX + width / 2; x++) {
				const key = `${x}/${y}`;
				if (tiles.has(key)) continue;
				// Around the world past the date line.
				const column = ((x % count) + count) % count;
				const image = new Image(TILE, TILE);
				tiles.set(key, image);
				image.alt = '';
				image.draggable = false;
				image.decoding = 'async';
				image.style.left = `${x * TILE - centerX}px`;
				image.style.top = `${y * TILE - centerY}px`;
				image.onload = () => {
					loaded = true;
					credit.hidden = false;
					image.classList.add('loaded');
				};
				image.onerror = () => {
					// Left out of the map, it is asked for again when the size changes.
					tiles.delete(key);
					image.remove();
					if (tiles.size === 0) giveUp();
				};
				image.src = source.url
					.replace('{s}', source.subdomains[(column + y) % source.subdomains.length] ?? '')
					.replace('{z}', String(ZOOM))
					.replace('{x}', String(column))
					.replace('{y}', String(y));
				layer.append(image);
			}
		}
	}

	const resize = new ResizeObserver(() => fill());
	resize.observe(node);
	const sight = new IntersectionObserver(
		(entries) => {
			if (!entries.some((entry) => entry.isIntersecting)) return;
			sight.disconnect();
			visible = true;
			start();
		},
		{ rootMargin: '300px' }
	);
	sight.observe(node);
	const online = () => {
		if (visible && !loaded) start();
	};
	window.addEventListener('online', online);

	return () => {
		clearTimeout(patience);
		resize.disconnect();
		sight.disconnect();
		window.removeEventListener('online', online);
		for (const tile of tiles.values()) tile.onload = tile.onerror = null;
	};
}

/** drawSnapshot as a Svelte action. */
export function mapSnapshot(node: HTMLElement, place: Place) {
	let stop = drawSnapshot(node, place);
	return {
		update(next: Place) {
			if (next.lat === place.lat && next.lng === place.lng) return;
			stop();
			node.replaceChildren();
			place = next;
			stop = drawSnapshot(node, place);
		},
		destroy: () => stop()
	};
}
