// SPDX-License-Identifier: AGPL-3.0-only

import { createFileRoute } from "@tanstack/react-router";
import { Sales } from "../../components/sales/Sales.tsx";

export const Route = createFileRoute("/console/sales/products/$productId")({
  component: OneProduct,
});

/** One product, or a new one. */
function OneProduct() {
  const { productId } = Route.useParams();
  return <Sales section="products" product={productId} />;
}
