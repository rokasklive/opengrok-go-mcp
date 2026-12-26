// SPDX-License-Identifier: Apache-2.0
package com.example.billing;

public class PaymentService {
    private final PaymentProcessor processor = new PaymentProcessor();

    public void pay(Order order) {
        processor.process(order);
    }
}
