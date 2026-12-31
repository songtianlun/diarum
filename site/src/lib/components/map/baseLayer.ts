import type * as Leaflet from 'leaflet';
import type { BaseMap } from './tiles';

/** Base maps that are blocked rarely fail outright; they just stay silent. */
const TILE_PATIENCE_MS = 8000;

/**
 * Adds a base map's tiles to map. `onstate` hears true when none of them
 * could be loaded, and false once one was.
 */
export function mountBase(L: typeof Leaflet, map: Leaflet.Map, source: BaseMap, maxZoom: number, onstate: (failing: boolean) => void): { layer: Leaflet.TileLayer; stop: () => void } {
	let loaded = false;
	let reported = false;
	let errors = 0;
	const fail = () => {
		if (loaded || reported) return;
		reported = true;
		onstate(true);
	};
	const layer = L.tileLayer(source.url, {
		subdomains: source.subdomains,
		maxZoom,
		maxNativeZoom: source.maxZoom,
		attribution: source.attribution
	});
	layer.on('tileload', () => {
		if (!loaded) onstate(false);
		loaded = true;
	});
	layer.on('tileerror', () => {
		if (++errors >= 4) fail();
	});
	const patience = setTimeout(fail, TILE_PATIENCE_MS);
	layer.addTo(map);
	return { layer, stop: () => clearTimeout(patience) };
}
