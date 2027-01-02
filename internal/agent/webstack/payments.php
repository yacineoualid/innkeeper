<?php
// SPDX-License-Identifier: AGPL-3.0-only
// Written by innkeeper-agent (ADR-0087); changes here are overwritten.
//
// The ways to pay that a copy can have without taking money: what the shop calls
// them, by what their names begin with, and which settings switch them to a test.
// A setting is a text, or a key and its value in a list. Each was read in the
// plugin's own code. Two programs need this: what holds a copy back, and what
// brings its settings to the live site, which keeps its own for these.

return [
    ['Stripe', '/^stripe(_|$)/', ['woocommerce_stripe_settings' => ['testmode', 'yes'], 'woocommerce_stripe_api_settings' => ['mode', 'test']]],
    ['PayPal', '/^(ppcp-|paypal$)/', [
        'woocommerce-ppcp-data-common' => ['sandbox_merchant', true], 'woocommerce-ppcp-settings' => ['sandbox_on', true],
        'woocommerce_paypal_settings' => ['testmode', 'yes'],
    ]],
    ['Mollie', '/^mollie_wc_gateway_/', ['mollie-payments-for-woocommerce_test_mode_enabled' => 'yes']],
    ['WooPayments', '/^woocommerce_payments/', ['woocommerce_woocommerce_payments_settings' => ['test_mode', 'yes']]],
    ['Klarna', '/^(klarna_payments|kco$)/', ['woocommerce_klarna_payments_settings' => ['testmode', 'yes'], 'woocommerce_kco_settings' => ['testmode', 'yes']]],
    ['Amazon Pay', '/^amazon_payments_advanced/', ['woocommerce_amazon_payments_advanced_settings' => ['sandbox', 'yes']]],
    ['Braintree', '/^braintree_(credit_card|paypal)$/', [
        'woocommerce_braintree_credit_card_settings' => ['environment', 'sandbox'], 'woocommerce_braintree_paypal_settings' => ['environment', 'sandbox'],
    ]],
    ['Square', '/^square_/', []], // by a constant, which copy.php sets
    ['Payfast', '/^payfast$/', ['woocommerce_payfast_settings' => ['testmode', 'yes']]],
    ['Paystack', '/^paystack/', ['woocommerce_paystack_settings' => ['testmode', 'yes']]],
    ['PayPlug', '/^(payplug|oney_)/', ['woocommerce_payplug_settings' => ['mode', 0]]],
    ['MultiSafepay', '/^multisafepay_/', ['multisafepay_testmode' => '1']],
];
