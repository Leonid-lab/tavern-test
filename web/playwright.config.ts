import { defineConfig } from "@playwright/test";
export default defineConfig({ testDir: "./tests", workers: 1, use: { baseURL: process.env.BASE_URL ?? "http://app:8080" } });
