import { createFileRoute } from "@tanstack/react-router";
import { OrchestrationView } from "../components/OrchestrationView";

export const Route = createFileRoute("/")({ component: OrchestrationView });
