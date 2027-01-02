<?php
// SPDX-License-Identifier: AGPL-3.0-only
// Written by innkeeper-agent (ADR-0087); changes here are overwritten.
//
// Has the live site count and make anew what it keeps of its pages and products,
// after some came from a copy, row by row, and no plugin heard of it:
//
//	wp eval-file copy-after.php

foreach (get_taxonomies() as $innkeeper_kind) {
    clean_taxonomy_cache($innkeeper_kind);
    $innkeeper_ids = get_terms(['taxonomy' => $innkeeper_kind, 'hide_empty' => false, 'fields' => 'tt_ids', 'number' => 5000]);
    if (is_array($innkeeper_ids) && $innkeeper_ids !== []) {
        wp_update_term_count_now($innkeeper_ids, $innkeeper_kind);
    }
}
// What WooCommerce looks up prices and stock in.
if (function_exists('wc_update_product_lookup_tables')) {
    wc_update_product_lookup_tables();
}
if (function_exists('wc_delete_product_transients')) {
    wc_delete_product_transients();
}
// Elementor writes styles for each page into files, with the page's address in them.
if (class_exists('\Elementor\Plugin') && isset(\Elementor\Plugin::$instance->files_manager)) {
    \Elementor\Plugin::$instance->files_manager->clear_cache();
}
