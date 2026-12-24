import { describe, expect, test } from "bun:test";
import { readFileSync } from "node:fs";
import { join } from "node:path";
import {
	inventoryUploadForPath,
	isRVToolsWorkbook,
	parseSourceVmIds,
	workbookSheetNames,
} from "./inventoryFiles";

function storedZip(name: string, contents: string) {
	const nameBytes = new TextEncoder().encode(name);
	const data = new TextEncoder().encode(contents);
	const local = new Uint8Array(30 + nameBytes.length + data.length);
	const view = new DataView(local.buffer);
	view.setUint32(0, 0x04034b50, true);
	view.setUint16(8, 0, true);
	view.setUint32(18, data.length, true);
	view.setUint32(22, data.length, true);
	view.setUint16(26, nameBytes.length, true);
	local.set(nameBytes, 30);
	local.set(data, 30 + nameBytes.length);

	const central = new Uint8Array(46 + nameBytes.length);
	const centralView = new DataView(central.buffer);
	centralView.setUint32(0, 0x02014b50, true);
	centralView.setUint16(10, 0, true);
	centralView.setUint32(20, data.length, true);
	centralView.setUint32(24, data.length, true);
	centralView.setUint16(28, nameBytes.length, true);
	central.set(nameBytes, 46);

	const eocd = new Uint8Array(22);
	const eocdView = new DataView(eocd.buffer);
	eocdView.setUint32(0, 0x06054b50, true);
	eocdView.setUint16(8, 1, true);
	eocdView.setUint16(10, 1, true);
	eocdView.setUint32(12, central.length, true);
	eocdView.setUint32(16, local.length, true);

	const out = new Uint8Array(local.length + central.length + eocd.length);
	out.set(local, 0);
	out.set(central, local.length);
	out.set(eocd, local.length + central.length);
	return out;
}

function xlsxFile(name: string, sheets: string[]) {
	const xml = `<?xml version="1.0"?><workbook><sheets>${sheets
		.map((sheet) => `<sheet name="${sheet}" sheetId="1"/>`)
		.join("")}</sheets></workbook>`;
	return new File([storedZip("xl/workbook.xml", xml)], name, {
		type: "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet",
	});
}

describe("inventory file routing", () => {
	test("reads workbook sheet names from an xlsx archive", async () => {
		const file = xlsxFile("export.xlsx", ["vInfo", "vDisk"]);
		expect(await workbookSheetNames(await file.arrayBuffer())).toEqual([
			"vInfo",
			"vDisk",
		]);
		expect(await isRVToolsWorkbook(file)).toBe(true);
	});

	test("routes Classic Cognos files and rejects RVTools on the Classic path", async () => {
		const classic = xlsxFile("cognos.xlsx", ["Device Inventory - Virtual"]);
		const rvtools = xlsxFile("export.xlsx", ["vInfo"]);
		expect(await inventoryUploadForPath("classic", classic)).toEqual({
			endpoint: "classic-import",
			reason: "file import cognos.xlsx",
		});
		await expect(inventoryUploadForPath("classic", rvtools)).rejects.toThrow(
			"Choose VMware to Hyper-V",
		);
	});

	test("routes RVTools workbooks and rejects Classic files on the VMware path", async () => {
		const rvtools = xlsxFile("export.xlsx", ["VInfo"]);
		const classic = new File(["{}"], "inventory.json", {
			type: "application/json",
		});
		expect(await inventoryUploadForPath("vmware", rvtools)).toEqual({
			endpoint: "rvtools",
			reason: "RVTools import export.xlsx",
		});
		await expect(inventoryUploadForPath("vmware", classic)).rejects.toThrow(
			"RVTools .xlsx",
		);
	});

	test("parses optional VMware VM names", () => {
		expect(parseSourceVmIds("")).toEqual([]);
		expect(parseSourceVmIds("rhelvm, windows 2022 template")).toEqual([
			"rhelvm",
			"windows 2022 template",
		]);
	});

	test("recognizes the sample RVTools workbooks", async () => {
		const assets = join(import.meta.dir, "..", "..", "..", "assets");
		for (const name of [
			"RVTools_export_all_2026-11-02_14.30.48 latest.xlsx",
			"latest RV tools' (1).xlsx",
		]) {
			const bytes = readFileSync(join(assets, name));
			const file = new File([bytes], name);
			expect(await isRVToolsWorkbook(file)).toBe(true);
		}
	});
});
