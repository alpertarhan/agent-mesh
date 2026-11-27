import { defineConfig } from "vite";

export default defineConfig({
	build: {
		outDir: "../internal/studio/dist",
		emptyOutDir: true,
		license: { fileName: "licenses.md" },
	},
});
