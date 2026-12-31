/** Base maps for the photo map, and the coordinates they are drawn in. */

export type BaseMapId = 'osm' | 'amap';

export interface BaseMap {
	id: BaseMapId;
	url: string;
	subdomains: string;
	maxZoom: number;
	attribution: string;
	/** Drawn in GCJ-02, the shifted coordinates maps of China must use. */
	gcj02?: boolean;
}

// Only services that work without an account or API key are listed: every
// Diarum install would otherwise need its own.
const OSM_CREDIT = '&copy; <a href="https://www.openstreetmap.org/copyright" target="_blank" rel="noopener">OpenStreetMap</a>';

export const BASE_MAPS: BaseMap[] = [
	{
		id: 'osm',
		url: 'https://tile.openstreetmap.org/{z}/{x}/{y}.png',
		subdomains: '',
		maxZoom: 19,
		attribution: OSM_CREDIT
	},
	{
		id: 'amap',
		url: 'https://webrd0{s}.is.autonavi.com/appmaptile?lang=zh_cn&size=1&scale=1&style=8&x={x}&y={y}&z={z}',
		subdomains: '1234',
		maxZoom: 18,
		attribution: '&copy; <a href="https://www.amap.com/" target="_blank" rel="noopener">高德地图</a>',
		gcj02: true
	}
];

export function baseMap(id: string | null | undefined): BaseMap {
	return BASE_MAPS.find((map) => map.id === id) ?? BASE_MAPS[0];
}

const BASE_KEY = 'photoMapBase';

/** The base map in use on this device, and whether the person picked it. */
export function storedBase(): { id: BaseMapId; chosen: boolean } {
	try {
		const stored = localStorage.getItem(BASE_KEY);
		const { id } = baseMap(stored);
		return { id, chosen: id === stored };
	} catch {
		// Storage may be blocked.
		return { id: BASE_MAPS[0].id, chosen: false };
	}
}

export function storeBase(id: BaseMapId) {
	try {
		localStorage.setItem(BASE_KEY, id);
	} catch {
		// The choice then lasts for this visit.
	}
}

/** The base map to move on to when one does not load, if any is left. */
export function nextBase(id: BaseMapId): BaseMapId | undefined {
	return BASE_MAPS[BASE_MAPS.findIndex((candidate) => candidate.id === id) + 1]?.id;
}

const { sin, cos, sqrt, abs, PI } = Math;
const EARTH_RADIUS = 6378245;
const ECCENTRICITY = 0.006693421622965943;

/**
 * Converts WGS84 (what cameras record) to GCJ-02. Without it photos on a
 * Chinese base map are off by some 500 m. Places outside China are not
 * shifted.
 */
export function wgs84ToGcj02(lat: number, lng: number): [number, number] {
	if (lng < 72.004 || lng > 137.8347 || lat < 0.8293 || lat > 55.8271) return [lat, lng];
	const x = lng - 105;
	const y = lat - 35;
	const ripple = (20 * sin(6 * x * PI) + 20 * sin(2 * x * PI)) * (2 / 3);
	let dLat = -100 + 2 * x + 3 * y + 0.2 * y * y + 0.1 * x * y + 0.2 * sqrt(abs(x)) + ripple;
	dLat += (20 * sin(y * PI) + 40 * sin((y / 3) * PI)) * (2 / 3);
	dLat += (160 * sin((y / 12) * PI) + 320 * sin((y * PI) / 30)) * (2 / 3);
	let dLng = 300 + x + 2 * y + 0.1 * x * x + 0.1 * x * y + 0.1 * sqrt(abs(x)) + ripple;
	dLng += (20 * sin(x * PI) + 40 * sin((x / 3) * PI)) * (2 / 3);
	dLng += (150 * sin((x / 12) * PI) + 300 * sin((x / 30) * PI)) * (2 / 3);
	const radLat = (lat / 180) * PI;
	const magic = 1 - ECCENTRICITY * sin(radLat) ** 2;
	return [
		lat + (dLat * 180) / (((EARTH_RADIUS * (1 - ECCENTRICITY)) / (magic * sqrt(magic))) * PI),
		lng + (dLng * 180) / ((EARTH_RADIUS / sqrt(magic)) * cos(radLat) * PI)
	];
}

/** The reverse of wgs84ToGcj02, good to about a metre. */
export function gcj02ToWgs84(lat: number, lng: number): [number, number] {
	// The shift changes slowly, so the shift at the shifted place is close;
	// a second round takes care of the rest.
	let [wLat, wLng] = [lat, lng];
	for (let round = 0; round < 2; round++) {
		const [sLat, sLng] = wgs84ToGcj02(wLat, wLng);
		wLat += lat - sLat;
		wLng += lng - sLng;
	}
	return [wLat, wLng];
}
