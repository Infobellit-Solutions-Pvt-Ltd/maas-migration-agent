import { useEffect, useRef, useState } from "react";

const ORIGIN = "https://embed.diagrams.net";
const VIEW_SRC =
	`${ORIGIN}/?embed=1&proto=json&spin=1&libraries=0&saveAndExit=0&noSaveBtn=1&chrome=0&ui=atlas`;
const EDIT_SRC =
	`${ORIGIN}/?embed=1&proto=json&spin=1&libraries=1&saveAndExit=0&noSaveBtn=1&ui=atlas`;

type Props = {
	xml: string;
	editMode: boolean;
	title?: string;
	height?: number;
	onExport?: (xml: string) => void;
	/** Increment to request one export; 0 means idle. */
	exportRequestId?: number;
};

export function DrawioEmbed({
	xml,
	editMode,
	title = "diagram",
	height = 720,
	onExport,
	exportRequestId = 0,
}: Props) {
	const iframeRef = useRef<HTMLIFrameElement>(null);
	const [ready, setReady] = useState(false);
	const xmlRef = useRef(xml);
	const onExportRef = useRef(onExport);
	const pendingRef = useRef<((xml: string) => void) | null>(null);
	const lastExportIdRef = useRef(0);
	const lastLoadedRef = useRef("");
	xmlRef.current = xml;
	onExportRef.current = onExport;

	useEffect(() => {
		setReady(false);
		lastLoadedRef.current = "";
	}, [editMode]);

	useEffect(() => {
		function onMessage(evt: MessageEvent) {
			if (evt.origin !== ORIGIN) return;
			let msg: { event?: string; xml?: string; data?: string } = {};
			try {
				msg = typeof evt.data === "string" ? JSON.parse(evt.data) : evt.data;
			} catch {
				return;
			}
			if (!msg || typeof msg !== "object") return;
			if (msg.event === "init") {
				setReady(true);
				return;
			}
			if (msg.event === "export" && pendingRef.current) {
				const cb = pendingRef.current;
				pendingRef.current = null;
				cb(msg.xml || msg.data || "");
			}
		}
		window.addEventListener("message", onMessage);
		return () => window.removeEventListener("message", onMessage);
	}, []);

	useEffect(() => {
		if (!ready || !xml) return;
		if (lastLoadedRef.current === xml) return;
		const frame = iframeRef.current?.contentWindow;
		if (!frame) return;
		lastLoadedRef.current = xml;
		frame.postMessage(
			JSON.stringify({ action: "load", xml, autosave: 0 }),
			ORIGIN,
		);
	}, [ready, xml]);

	useEffect(() => {
		if (!exportRequestId || exportRequestId === lastExportIdRef.current) return;
		if (!ready) return;
		const frame = iframeRef.current?.contentWindow;
		const finish = onExportRef.current;
		if (!frame || !finish) return;

		lastExportIdRef.current = exportRequestId;
		let settled = false;
		pendingRef.current = (out) => {
			settled = true;
			finish(out || xmlRef.current);
		};
		frame.postMessage(
			JSON.stringify({ action: "export", format: "xml", spinKey: "export" }),
			ORIGIN,
		);
		const t = window.setTimeout(() => {
			if (!settled && pendingRef.current) {
				pendingRef.current = null;
				finish(xmlRef.current);
			}
		}, 15000);
		return () => {
			window.clearTimeout(t);
			pendingRef.current = null;
		};
	}, [exportRequestId, ready]);

	if (!xml) {
		return (
			<div className="diagram-empty muted">
				No draw.io diagram loaded yet.
			</div>
		);
	}

	return (
		<iframe
			key={editMode ? "edit" : "view"}
			ref={iframeRef}
			className="diagram-frame"
			title={title}
			src={editMode ? EDIT_SRC : VIEW_SRC}
			style={{ height }}
		/>
	);
}

export function downloadDrawio(xml: string, filename: string) {
	const blob = new Blob([xml], { type: "application/xml" });
	const url = URL.createObjectURL(blob);
	const a = document.createElement("a");
	a.href = url;
	a.download = filename;
	a.click();
	URL.revokeObjectURL(url);
}
