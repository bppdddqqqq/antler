import unittest

from tipsplit.tip import with_tip


class TipTest(unittest.TestCase):
    def test_fifteen_percent(self):
        self.assertEqual(with_tip(1000, 15), 1150)


if __name__ == "__main__":
    unittest.main()
