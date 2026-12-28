/**
 * Carries a HEIC photo's EXIF block (when and where it was taken, the camera)
 * over to the JPEG it is converted to: decoding keeps only the pixels, and
 * the photo map needs the location.
 */

const ORIENTATION = 0x0112;

interface Box {
	type: string;
	/** Where the content starts and the box ends. */
	start: number;
	end: number;
}

function boxes(view: DataView, start: number, end: number): Box[] {
	const found: Box[] = [];
	for (let at = start; at + 8 <= end; ) {
		let size = view.getUint32(at);
		let header = 8;
		if (size === 1) {
			if (at + 16 > end) break;
			size = Number(view.getBigUint64(at + 8));
			header = 16;
		} else if (size === 0) {
			size = end - at;
		}
		if (size < header || at + size > end) break;
		const type = String.fromCharCode(view.getUint8(at + 4), view.getUint8(at + 5), view.getUint8(at + 6), view.getUint8(at + 7));
		found.push({ type, start: at + header, end: at + size });
		at += size;
	}
	return found;
}

/** The ID of the item that holds the EXIF block, from the item info box. */
function exifItemId(view: DataView, iinf: Box): number | null {
	const entries = iinf.start + 4 + (view.getUint8(iinf.start) === 0 ? 2 : 4);
	for (const infe of boxes(view, entries, iinf.end)) {
		const version = view.getUint8(infe.start);
		if (infe.type !== 'infe' || version < 2) continue;
		const wide = version > 2;
		const typeAt = infe.start + 4 + (wide ? 4 : 2) + 2;
		if (view.getUint32(typeAt) !== 0x45786966) continue; // "Exif"
		return wide ? view.getUint32(infe.start + 4) : view.getUint16(infe.start + 4);
	}
	return null;
}

/** Where an item's bytes are, when stored in one piece. */
function itemLocation(view: DataView, iloc: Box, id: number, idat?: Box): [number, number] | null {
	const version = view.getUint8(iloc.start);
	let at = iloc.start + 4;
	const sizes = view.getUint16(at);
	at += 2;
	const offsetSize = sizes >> 12;
	const lengthSize = (sizes >> 8) & 15;
	const baseSize = (sizes >> 4) & 15;
	const indexSize = version > 0 ? sizes & 15 : 0;
	const read = (size: number) => {
		const value = size === 8 ? Number(view.getBigUint64(at)) : size === 4 ? view.getUint32(at) : size === 2 ? view.getUint16(at) : 0;
		at += size;
		return value;
	};
	const count = read(version < 2 ? 2 : 4);
	for (let i = 0; i < count; i++) {
		const item = read(version < 2 ? 2 : 4);
		const method = version > 0 ? read(2) & 15 : 0;
		at += 2; // data reference
		const base = read(baseSize);
		const extents = read(2);
		for (let extent = 0; extent < extents; extent++) {
			at += indexSize;
			const offset = read(offsetSize);
			const length = read(lengthSize);
			if (item !== id || extents !== 1) continue;
			if (method === 0) return [base + offset, length];
			if (method === 1 && idat) return [idat.start + base + offset, length];
			return null;
		}
	}
	return null;
}

/** The TIFF data of a HEIC file's EXIF block, or null. */
export function heicExif(buffer: ArrayBuffer): Uint8Array | null {
	try {
		const view = new DataView(buffer);
		const meta = boxes(view, 0, buffer.byteLength).find((box) => box.type === 'meta');
		if (!meta) return null;
		const parts = boxes(view, meta.start + 4, meta.end);
		const part = (type: string) => parts.find((box) => box.type === type);
		const iinf = part('iinf');
		const iloc = part('iloc');
		if (!iinf || !iloc) return null;
		const id = exifItemId(view, iinf);
		const location = id === null ? null : itemLocation(view, iloc, id, part('idat'));
		if (!location) return null;
		const [offset, length] = location;
		// The block opens with how far the TIFF data is from its fifth byte.
		const tiff = offset + 4 + view.getUint32(offset);
		if (length < 12 || tiff + 8 > offset + length || offset + length > buffer.byteLength) return null;
		return new Uint8Array(buffer.slice(tiff, offset + length));
	} catch {
		return null; // reading past the end of a damaged file
	}
}

/** Resets the orientation: the converted pixels are already upright. */
function setUpright(tiff: Uint8Array): boolean {
	const view = new DataView(tiff.buffer, tiff.byteOffset, tiff.byteLength);
	const mark = view.getUint16(0);
	if (mark !== 0x4949 && mark !== 0x4d4d) return false;
	const little = mark === 0x4949;
	const directory = view.getUint32(4, little);
	const count = view.getUint16(directory, little);
	for (let i = 0; i < count; i++) {
		const entry = directory + 2 + i * 12;
		if (view.getUint16(entry, little) === ORIENTATION) view.setUint16(entry + 8, 1, little);
	}
	return true;
}

/**
 * Returns the JPEG with the EXIF block of the HEIC it was made from. Best
 * effort: without a usable block the JPEG comes back as it is.
 */
export async function withHeicExif(jpeg: Blob, heic: Blob): Promise<Blob> {
	try {
		const tiff = heicExif(await heic.arrayBuffer());
		// A JPEG segment holds 64 KB, its length and the EXIF marker included.
		if (!tiff || tiff.length + 8 > 0xffff || !setUpright(tiff)) return jpeg;
		const head = new Uint8Array(await jpeg.slice(0, 2).arrayBuffer());
		if (head[0] !== 0xff || head[1] !== 0xd8) return jpeg;
		const size = tiff.length + 8;
		const segment = new Uint8Array([0xff, 0xe1, size >> 8, size & 0xff, 0x45, 0x78, 0x69, 0x66, 0, 0]);
		return new Blob([head, segment, tiff as BlobPart, jpeg.slice(2)], { type: 'image/jpeg' });
	} catch {
		return jpeg;
	}
}
