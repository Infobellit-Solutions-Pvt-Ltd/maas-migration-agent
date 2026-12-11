/// <reference types="vite/client" />

interface ImportMetaEnv {
	readonly VITE_AGENTS_API_URL?: string;
}

interface ImportMeta {
	readonly env: ImportMetaEnv;
}
