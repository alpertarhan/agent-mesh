import { defineConfig } from "@playwright/test";
export default defineConfig({
	testDir: "./e2e",
	use: {
		headless: true,
		viewport: { width: 1260, height: 820 },
		launchOptions: { executablePath: process.env.STUDIO_TEST_CHROME },
	},
	workers: 1,
});
