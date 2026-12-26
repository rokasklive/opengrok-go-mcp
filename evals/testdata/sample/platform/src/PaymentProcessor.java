// SPDX-License-Identifier: Apache-2.0
package com.example.billing;

/** Processes payments & refunds. */
public class PaymentProcessor implements Processor {
    public void process(Order order) {
        order.settle();
    }
}
