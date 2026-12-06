import { StrictMode } from "react";
import { createRoot } from "react-dom/client";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { RouterProvider } from "@tanstack/react-router";
import { makeRouter } from "./router";
import "./styles.css";

const queryClient = new QueryClient();
const router = makeRouter();

const rootElement = document.getElementById("root");
if (!rootElement) {
  throw new Error("Element #root fehlt");
}

createRoot(rootElement).render(
  <StrictMode>
    <QueryClientProvider client={queryClient}>
      <RouterProvider router={router} />
    </QueryClientProvider>
  </StrictMode>,
);
