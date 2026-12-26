// SPDX-License-Identifier: Apache-2.0
package com.example.billing;

public class RefundProcessor extends PaymentProcessor {
    @Override
    public void process(Order order) {
        order.refund();
    }
}
