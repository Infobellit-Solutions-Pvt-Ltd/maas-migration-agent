import tailwindcss from "@tailwindcss/vite";
import { tanstackRouter } from "@tanstack/router-plugin/vite";
import viteReact from "@vitejs/plugin-react";
import { defineConfig } from "vite";

const config = defineConfig({
	resolve: { tsconfigPaths: true },
	server: {
		port: 3000,
		// 0.0.0.0 so Windows can reach WSL via http://localhost:3000 (WSL localhost forwarding).
		host: true,
		strictPort: true,
	},
	plugins: [
		tanstackRouter({
			target: "react",
			autoCodeSplitting: true,
		}),
		tailwindcss(),
		viteReact(),
	],
});

export default config;
