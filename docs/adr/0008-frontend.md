# 0008. Frontend stack and one web app

- **Status**: Accepted
- **Date**: 2026-12-06

## Context

Innkeeper has three web areas: the Admin console, the Customer panel and the storefront with checkout. They share the design system, the API client and many components. The team is two people, so the amount of separate build and deployment machinery must stay small.

## Decision

1. **One web app** (`web/app`) with three route areas: `/console`, `/panel` and `/store`. Each area is a separate lazily loaded chunk, so customers never download console code. Authorization is always enforced by the API, not by the UI.
2. **Stack**: TypeScript (strict), React, Vite, TanStack Router (file-based, typed routes) and TanStack Query, Tailwind CSS v4, Radix UI primitives, and Connect-ES clients generated from the API contract (ADR-0002).
3. **Shared packages** in `web/packages/` (Apache-2.0):
   - `tokens`: design tokens from the brand kit (CSS custom properties and a Tailwind theme);
   - `api`: generated API types and client helpers;
   - `ui`: the component library (added with the design system work).
4. **Tooling**: pnpm workspaces, **Biome** for linting and formatting, **Vitest** for unit tests, **Playwright** for end-to-end tests, Storybook for components.
5. **Delivery**: the production build is embedded into the `innkeeper-core` binary and served by it, so a single binary serves the UI and the API. During development, the Vite dev server proxies API calls to a local `innkeeper-core`.
6. **Accessibility** (WCAG 2.2 AA) and translations (ICU messages) are part of every component from the start.
7. The storefront stays a route area until a separate server-rendered storefront is built after 1.0 (plan §11.4); product pages are pre-rendered for search engines.

## Consequences

- One build, one deployment artefact, one place for shared code.
- Route-level code splitting keeps each area's bundle small.
- A future split into separate apps is possible because the areas share only packages.

## Alternatives considered

- **Three separate apps**: cleaner boundaries, but three builds and deployments for a team of two.
- **Next.js**: strong server rendering, but needs a Node.js server in production; Innkeeper ships Go binaries.
- **ESLint and Prettier**: more configuration and slower than Biome for the same result.
