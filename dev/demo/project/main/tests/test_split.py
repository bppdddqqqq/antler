import unittest

from tipsplit import split


class SplitTest(unittest.TestCase):
    def test_even_split(self):
        self.assertEqual(split(900, 3), [300, 300, 300])

    def test_leftover_cents_go_to_the_first_shares(self):
        self.assertEqual(split(1000, 3), [334, 333, 333])

    def test_nobody_to_split_between(self):
        with self.assertRaisesRegex(ValueError, "at least one person"):
            split(1000, 0)


if __name__ == "__main__":
    unittest.main()
