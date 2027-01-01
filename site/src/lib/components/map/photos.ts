import type { CheckinPoint } from '$lib/api/checkins';
import type { PhotoPoint } from '$lib/api/photoMap';
import { localDay } from '$lib/components/media/galleryFeed';
import { getIntlLocale } from '$lib/i18n';
import { variantUrl } from '$lib/utils/imageDisplay';
import { getMediaLiveUrl, getMediaUrl } from '$lib/utils/uploadImage';

/** A check-in made by hand, ready to show. */
export interface MapCheckin {
	kind: 'checkin';
	id: string;
	lat: number;
	lng: number;
	day: string;
	/** Local time ("2024-05-01 10:20:30"). */
	time: string;
	name: string;
	address: string;
	note: string;
}

/** Anything on the map: every located photo is a check-in too. */
export type MapSpot = MapPhoto | MapCheckin;

export function toMapSpot(point: CheckinPoint): MapSpot {
	if (point.photo) return toMapPhoto(point.photo);
	const { id, lat, lng, date, time, name, address, note } = point;
	return { kind: 'checkin', id, lat, lng, day: date, time, name, address, note };
}

/** A located photo, ready to show. */
export interface MapPhoto {
	kind: 'photo';
	id: string;
	lat: number;
	lng: number;
	/**
	 * The photo's day: like the media library its entry's, for a photo no
	 * entry uses the day it was taken, or uploaded when that is unknown.
	 */
	day: string;
	src: string;
	thumb: string;
	live?: string;
	title: string;
	taken: string;
	/** Days of the entries it is in. */
	diaries: string[];
}

export function toMapPhoto(point: PhotoPoint): MapPhoto {
	const media = { ...point, owner: '' };
	const src = getMediaUrl(media);
	return {
		kind: 'photo',
		id: point.id,
		lat: point.lat,
		lng: point.lng,
		day: point.date || point.taken.slice(0, 10) || localDay(point.created),
		src,
		thumb: variantUrl(src, 'th') ?? src,
		live: getMediaLiveUrl(media) ?? undefined,
		title: point.name || point.file,
		taken: point.taken,
		diaries: point.diaries
	};
}

function parseDay(day: string): Date {
	const [year, month, date] = day.split('-').map(Number);
	return new Date(year, month - 1, date);
}

export function formatDay(day: string): string {
	return parseDay(day).toLocaleDateString(getIntlLocale(), { year: 'numeric', month: 'short', day: 'numeric' });
}

/** "May 1 – 3, 2024", as short as the locale allows. */
export function formatDayRange(from: string, to: string): string {
	if (from === to) return formatDay(from);
	const format = new Intl.DateTimeFormat(getIntlLocale(), { year: 'numeric', month: 'short', day: 'numeric' });
	return format.formatRange(parseDay(from), parseDay(to));
}

export function formatTaken(taken: string): string {
	const date = new Date(taken.replace(' ', 'T'));
	if (Number.isNaN(date.getTime())) return taken;
	return date.toLocaleString(getIntlLocale(), { year: 'numeric', month: 'short', day: 'numeric', hour: '2-digit', minute: '2-digit' });
}

/** "10:20" */
export function formatClock(time: string): string {
	return time.slice(11, 16);
}

/** The first and last day of spots, in any order. */
export function daySpan(photos: { day: string }[]): { from: string; to: string } | null {
	if (photos.length === 0) return null;
	let from = photos[0].day;
	let to = from;
	for (const { day } of photos) {
		if (day < from) from = day;
		if (day > to) to = day;
	}
	return { from, to };
}

/** "31.23042° N, 121.47370° E" */
export function formatCoordinates(lat: number, lng: number): string {
	return `${Math.abs(lat).toFixed(5)}° ${lat < 0 ? 'S' : 'N'}, ${Math.abs(lng).toFixed(5)}° ${lng < 0 ? 'W' : 'E'}`;
}
