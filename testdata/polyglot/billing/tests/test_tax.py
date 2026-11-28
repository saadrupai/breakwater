from billing.tax import tax


def test_tax():
    assert tax(100, 0.15) == 15
