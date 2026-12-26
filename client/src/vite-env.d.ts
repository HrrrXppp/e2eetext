/// <reference types="vite/client" />

interface ImportMetaEnv {
  readonly VITE_APP_VERSION: string;
  readonly VITE_DONATE_URL?: string;
  readonly VITE_WS_SERVICE_ORIGIN?: string;
}

interface ImportMeta {
  readonly env: ImportMetaEnv;
}
