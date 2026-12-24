import type { MigrationPath } from "./session";

export type InventoryUpload = {
	endpoint: "classic-import" | "rvtools";
	reason: string;
};

function u16(data: Uint8Array, offset: number) {
	return data[offset] | (data[offset + 1] << 8);
}

function u32(data: Uint8Array, offset: number) {
	return (
		(data[offset] |
			(data[offset + 1] << 8) |
			(data[offset + 2] << 16) |
			(data[offset + 3] << 24)) >>>
		0
	);
}

async function inflateRaw(data: Uint8Array) {
	if (typeof DecompressionStream === "undefined") {
		throw new Error("This browser cannot inspect workbook sheets");
	}
	const copy = new Uint8Array(data.byteLength);
	copy.set(data);
	const stream = new Blob([copy])
		.stream()
		.pipeThrough(new DecompressionStream("deflate-raw"));
	return new Uint8Array(await new Response(stream).arrayBuffer());
}

function findEndOfCentralDirectory(data: Uint8Array) {
	const min = Math.max(0, data.length - 22 - 0xffff);
	for (let i = data.length - 22; i >= min; i--) {
		if (u32(data, i) === 0x06054b50) return i;
	}
	return -1;
}

async function zipEntry(data: Uint8Array, want: string) {
	const eocd = findEndOfCentralDirectory(data);
	if (eocd < 0) return null;
	const entries = u16(data, eocd + 10);
	let offset = u32(data, eocd + 16);
	for (let i = 0; i < entries; i++) {
		if (u32(data, offset) !== 0x02014b50) return null;
		const method = u16(data, offset + 10);
		const compressed = u32(data, offset + 20);
		const nameLen = u16(data, offset + 28);
		const extraLen = u16(data, offset + 30);
		const commentLen = u16(data, offset + 32);
		const localOffset = u32(data, offset + 42);
		const name = new TextDecoder().decode(
			data.subarray(offset + 46, offset + 46 + nameLen),
		);
		offset += 46 + nameLen + extraLen + commentLen;
		if (name !== want) continue;
		if (u32(data, localOffset) !== 0x04034b50) return null;
		const localName = u16(data, localOffset + 26);
		const localExtra = u16(data, localOffset + 28);
		const start = localOffset + 30 + localName + localExtra;
		const payload = data.subarray(start, start + compressed);
		if (method === 0) return payload;
		if (method === 8) return inflateRaw(payload);
		return null;
	}
	return null;
}

function normalizeSheet(value: string) {
	return value.toLowerCase().replace(/[^a-z0-9#%]/g, "");
}

export async function workbookSheetNames(data: ArrayBuffer | Uint8Array) {
	const bytes = data instanceof Uint8Array ? data : new Uint8Array(data);
	const xml = await zipEntry(bytes, "xl/workbook.xml");
	if (!xml) return [];
	const text = new TextDecoder().decode(xml);
	return [...text.matchAll(/<sheet\b[^>]*\bname="([^"]+)"/g)].map(
		(match) => match[1],
	);
}

export async function isRVToolsWorkbook(file: File) {
	if (!file.name.toLowerCase().endsWith(".xlsx")) return false;
	try {
		const sheets = await workbookSheetNames(await file.arrayBuffer());
		return sheets.some((name) => normalizeSheet(name) === "vinfo");
	} catch {
		return false;
	}
}

export async function inventoryUploadForPath(
	path: MigrationPath,
	file: File,
): Promise<InventoryUpload> {
	const rvtools = await isRVToolsWorkbook(file);
	if (path === "classic") {
		if (rvtools) {
			throw new Error(
				"This workbook is an RVTools export. Choose VMware to Hyper-V to import it.",
			);
		}
		return {
			endpoint: "classic-import",
			reason: `file import ${file.name}`,
		};
	}
	if (!file.name.toLowerCase().endsWith(".xlsx")) {
		throw new Error("VMware import requires an RVTools .xlsx workbook");
	}
	if (!rvtools) {
		throw new Error(
			"This file is not an RVTools workbook. Choose Classic to VPC for Cognos Excel, TSV, or JSON.",
		);
	}
	return {
		endpoint: "rvtools",
		reason: `RVTools import ${file.name}`,
	};
}

export function parseSourceVmIds(raw: string) {
	return raw
		.split(/[\n,]/)
		.map((value) => value.trim())
		.filter(Boolean);
}
