export type LocateFailure = 'insecure' | 'unsupported' | 'denied' | 'unavailable';

export interface Position {
	/** WGS84 degrees. */
	lat: number;
	lng: number;
	/** Metres. */
	accuracy: number;
}

export class LocateError extends Error {
	constructor(public reason: LocateFailure) {
		super(reason);
	}
}

function ask(options: PositionOptions): Promise<GeolocationPosition> {
	return new Promise((resolve, reject) => navigator.geolocation.getCurrentPosition(resolve, reject, options));
}

/** Asks the browser where the device is; fails with a LocateError. */
export async function currentPosition(): Promise<Position> {
	// Browsers only tell pages served over HTTPS (or from localhost).
	if (!window.isSecureContext) throw new LocateError('insecure');
	if (!('geolocation' in navigator)) throw new LocateError('unsupported');
	const denied = (reason: unknown) => (reason as GeolocationPositionError)?.code === 1;
	try {
		const { coords } = await ask({ enableHighAccuracy: true, timeout: 10_000, maximumAge: 30_000 }).catch((reason) => {
			if (denied(reason)) throw reason;
			// Without GPS, or indoors, a rough position beats none.
			return ask({ enableHighAccuracy: false, timeout: 10_000, maximumAge: 300_000 });
		});
		return { lat: coords.latitude, lng: coords.longitude, accuracy: coords.accuracy };
	} catch (reason) {
		throw new LocateError(denied(reason) ? 'denied' : 'unavailable');
	}
}
