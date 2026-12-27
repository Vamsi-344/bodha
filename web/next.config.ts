import type { NextConfig } from "next";

const apiOrigin = process.env.BODHA_API_ORIGIN || "http://127.0.0.1:8080";
if (process.env.VERCEL && (!process.env.BODHA_API_ORIGIN || !apiOrigin.startsWith("https://"))) {
  throw new Error("Set BODHA_API_ORIGIN to the HTTPS Bodha API URL before deploying.");
}

const nextConfig: NextConfig = {
  async rewrites() {
    return [
      {
        source: "/api/:path*",
        destination: `${apiOrigin.replace(/\/$/, "")}/api/:path*`,
      },
    ];
  },
};
export default nextConfig;
