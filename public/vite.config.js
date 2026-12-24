import { defineConfig } from "vitest/config";

export default defineConfig(({ comand, mode }) => {
    return {
        plugins: [],
        test: {
            global: true,
            environment: "jsdom",
            setupFiles: ["./vite.setup.js"],
            server: {
                deps: {
                    external: [
                        /assets\/lib\/vendor\/pdfjs\/pdf\.js$/,
                        /assets\/lib\/vendor\/pdfjs\/pdf\.worker\.js$/,
                    ],
                },
            },
        }
    };
});
