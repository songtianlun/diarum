import { pb } from './client';
import { writable } from 'svelte/store';
import { getIntlLocale } from '$lib/i18n';
import type { PhotoPoint } from './photoMap';

/** A place the user checked in at. */
export interface Checkin {
	id: string;
	/** WGS84 degrees. */
	lat: number;
	lng: number;
	/** Local time at the place ("2024-05-01 10:20:30"); '' for a photo that does not know. */
	time: string;
	/** The day (YYYY-MM-DD) it belongs to. */
	date: string;
	name: string;
	/** What a map service calls the place; '' when unknown. */
	address: string;
	note: string;
	created: string;
	updated: string;
}

/** Any check-in: one made by hand, or a photo that knows where it was taken. */
export interface CheckinPoint extends Checkin {
	source: 'manual' | 'photo';
	photo?: PhotoPoint;
}

export interface CheckinInput {
	lat: number;
	lng: number;
	/** Local time; left out, an existing check-in keeps its own. */
	time?: string;
	name: string;
	address: string;
	note: string;
}

/** Goes up whenever a check-in is made, for lists of them to refresh. */
export const checkinsRevision = writable(0);

async function request<T>(path = '', method = 'GET', body?: unknown): Promise<T> {
	const response = await fetch(`/api/v1/checkins${path}`, {
		method,
		headers: {
			Authorization: `Bearer ${pb.authStore.token}`,
			...(body ? { 'Content-Type': 'application/json' } : {})
		},
		body: body ? JSON.stringify(body) : undefined
	});
	if (response.status === 204) return undefined as T;
	const result = await response.json().catch(() => ({}));
	if (!response.ok) throw new Error(result?.message || `Request failed (${response.status})`);
	return result as T;
}

/** Check-ins and located photos, newest first; of one day when given. */
export async function listCheckins(day = ''): Promise<CheckinPoint[]> {
	const query = day ? `?start=${day}&end=${day}` : '';
	return (await request<{ checkins: CheckinPoint[] }>(query)).checkins;
}

/** What the place is called; both are empty when nobody knows. */
export function lookupPlace(lat: number, lng: number): Promise<{ name: string; address: string }> {
	return request('/place', 'POST', { lat, lng, lang: getIntlLocale() });
}

export async function createCheckin(input: CheckinInput): Promise<CheckinPoint> {
	const saved = await request<CheckinPoint>('', 'POST', input);
	checkinsRevision.update((revision) => revision + 1);
	return saved;
}

export function updateCheckin(id: string, input: CheckinInput): Promise<CheckinPoint> {
	return request(`/${encodeURIComponent(id)}`, 'PUT', input);
}

export function deleteCheckin(id: string): Promise<void> {
	return request(`/${encodeURIComponent(id)}`, 'DELETE');
}
