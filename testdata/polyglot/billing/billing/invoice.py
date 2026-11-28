def invoice_total(lines):
    total = 0
    for amount in lines:
        total += amount
    return total
