package transfer_test

// The shared cases of the server and of the review of the web app (importer/__tests__/sbase_selection.json and
// sbase_field_types.json in base-ui, which must give the same results). They are kept here as text so that the Go tests
// need no data file.

const sbaseSelectionJSON = `{
  "file": {
    "base": {
      "title": "Shop"
    },
    "schema": {
      "tables": [
        {
          "key": "t_customers",
          "title": "Customers",
          "order_index": 1,
          "primary_key": [
            "f_name"
          ],
          "fields": [
            {
              "key": "f_name",
              "title": "Name",
              "uidt": "text"
            },
            {
              "key": "f_email",
              "title": "Email",
              "uidt": "email"
            },
            {
              "key": "f_orders",
              "title": "Orders",
              "uidt": "links",
              "meta": {
                "relation": {
                  "with": "@t_orders",
                  "type": "has-many"
                },
                "relation_id": "@r_oc",
                "entity_role": "target"
              }
            }
          ]
        },
        {
          "key": "t_orders",
          "title": "Orders",
          "order_index": 2,
          "fields": [
            {
              "key": "f_title",
              "title": "Title",
              "uidt": "text"
            },
            {
              "key": "f_customer",
              "title": "Customer",
              "uidt": "links",
              "meta": {
                "relation": {
                  "with": "@t_customers",
                  "type": "has-many"
                },
                "relation_id": "@r_oc",
                "entity_role": "source"
              }
            },
            {
              "key": "f_cust_email",
              "title": "Customer email",
              "uidt": "lookup",
              "meta": {
                "relation_id": "@r_oc",
                "lookup_column_id": "@f_email"
              }
            },
            {
              "key": "f_total",
              "title": "Total",
              "uidt": "number"
            },
            {
              "key": "f_notes",
              "title": "Notes",
              "uidt": "text"
            }
          ],
          "views": [
            {
              "key": "v_big",
              "title": "Big orders",
              "type": "grid",
              "meta": {
                "fieldConfig": [
                  {
                    "id": "@f_title"
                  },
                  {
                    "id": "@f_total"
                  },
                  {
                    "id": "@f_notes"
                  }
                ],
                "filters": [
                  {
                    "column": "@f_title",
                    "op": "eq"
                  },
                  {
                    "column": "@f_total",
                    "op": "gt"
                  }
                ]
              }
            }
          ]
        }
      ]
    },
    "data": {
      "row_counts": {
        "t_customers": 3,
        "t_orders": 4
      },
      "tables": {
        "t_customers": {
          "rows": [
            {
              "_rid": "r1",
              "values": {
                "f_name": "Ana",
                "f_email": "a@x.com"
              }
            },
            {
              "_rid": "r1b",
              "values": {
                "f_name": "Ana",
                "f_email": "a@x.com"
              }
            },
            {
              "_rid": "r1c",
              "values": {
                "f_name": "",
                "f_email": null
              }
            }
          ]
        },
        "t_orders": {
          "rows": [
            {
              "_rid": "r2",
              "values": {
                "f_title": "A-1",
                "f_total": 10,
                "f_notes": "hi",
                "f_customer": [
                  "r1"
                ]
              }
            },
            {
              "_rid": "r3",
              "values": {
                "f_title": "  A-1 ",
                "f_total": 10,
                "f_notes": "hi",
                "f_customer": [
                  "r1"
                ]
              }
            },
            {
              "_rid": "r4",
              "values": {
                "f_title": "",
                "f_total": null,
                "f_notes": null
              }
            },
            {
              "_rid": "r5",
              "values": {
                "f_title": "B-1",
                "f_total": 5,
                "f_notes": "",
                "f_customer": [
                  "r1b"
                ]
              }
            }
          ]
        }
      }
    }
  },
  "cases": [
    {
      "name": "nothing chosen imports the file as it is",
      "config": {
        "tables": {}
      },
      "tables": {
        "t_customers": [
          "f_name",
          "f_email",
          "f_orders"
        ],
        "t_orders": [
          "f_title",
          "f_customer",
          "f_cust_email",
          "f_total",
          "f_notes"
        ]
      }
    },
    {
      "name": "a table left out takes the links to it and the lookups through them",
      "config": {
        "tables": {
          "t_customers": {
            "include": false
          }
        }
      },
      "tables": {
        "t_orders": [
          "f_title",
          "f_total",
          "f_notes"
        ]
      },
      "rows": {
        "t_orders": 4
      },
      "notes": [
        "Customer"
      ]
    },
    {
      "name": "a field left out takes the lookup that reads it",
      "config": {
        "tables": {
          "t_customers": {
            "fields": {
              "f_email": {
                "include": false
              }
            }
          }
        }
      },
      "tables": {
        "t_customers": [
          "f_name",
          "f_orders"
        ],
        "t_orders": [
          "f_title",
          "f_customer",
          "f_total",
          "f_notes"
        ]
      }
    },
    {
      "name": "a link left out takes the other end of it and the lookups through it",
      "config": {
        "tables": {
          "t_orders": {
            "fields": {
              "f_customer": {
                "include": false
              }
            }
          }
        }
      },
      "tables": {
        "t_customers": [
          "f_name",
          "f_email"
        ],
        "t_orders": [
          "f_title",
          "f_total",
          "f_notes"
        ]
      }
    },
    {
      "name": "a view stays and loses the field in its layout",
      "config": {
        "tables": {
          "t_orders": {
            "fields": {
              "f_notes": {
                "include": false
              }
            }
          }
        }
      },
      "tables": {
        "t_customers": [
          "f_name",
          "f_email",
          "f_orders"
        ],
        "t_orders": [
          "f_title",
          "f_customer",
          "f_cust_email",
          "f_total"
        ]
      },
      "views": {
        "v_big": {
          "fieldConfig": [
            "@f_title",
            "@f_total"
          ],
          "filters": [
            "@f_title",
            "@f_total"
          ]
        }
      }
    },
    {
      "name": "a view that filters on a removed field is not imported",
      "config": {
        "tables": {
          "t_orders": {
            "fields": {
              "f_total": {
                "include": false
              }
            }
          }
        }
      },
      "noViews": [
        "v_big"
      ]
    },
    {
      "name": "titles are renamed by key",
      "config": {
        "tables": {
          "t_orders": {
            "title": "Orders 2026",
            "fields": {
              "f_title": {
                "title": "Name"
              }
            }
          }
        }
      },
      "titles": {
        "t_orders": "Orders 2026",
        "f_title": "Name"
      }
    },
    {
      "name": "the rows of a field left out lose its value",
      "config": {
        "tables": {
          "t_orders": {
            "fields": {
              "f_notes": {
                "include": false
              }
            }
          }
        }
      },
      "rowValues": {
        "t_orders": [
          "f_title",
          "f_total",
          "f_customer"
        ]
      }
    },
    {
      "name": "a table that is not in the file is refused",
      "config": {
        "tables": {
          "t_missing": {
            "include": false
          }
        }
      },
      "error": "t_missing"
    },
    {
      "name": "a field that is not in the table is refused",
      "config": {
        "tables": {
          "t_orders": {
            "fields": {
              "f_nope": {
                "include": false
              }
            }
          }
        }
      },
      "error": "f_nope"
    },
    {
      "name": "a table whose primary key column is left out is not imported",
      "config": {
        "tables": {
          "t_customers": {
            "fields": {
              "f_name": {
                "include": false
              }
            }
          }
        }
      },
      "notes": [
        "table \"Customers\""
      ]
    },
    {
      "name": "a table with no field left is refused",
      "config": {
        "tables": {
          "t_orders": {
            "fields": {
              "f_title": {
                "include": false
              },
              "f_total": {
                "include": false
              },
              "f_notes": {
                "include": false
              },
              "f_customer": {
                "include": false
              }
            }
          }
        }
      },
      "error": "no field left"
    },
    {
      "name": "leaving out every table is refused",
      "config": {
        "tables": {
          "t_orders": {
            "include": false
          },
          "t_customers": {
            "include": false
          }
        }
      },
      "error": "no table is left"
    },
    {
      "name": "an empty title is refused",
      "config": {
        "tables": {
          "t_orders": {
            "title": "  "
          }
        }
      },
      "error": "title"
    },
    {
      "name": "remove empty rows leaves out the rows with nothing in them",
      "config": {
        "tables": {
          "t_customers": {
            "settings": {
              "remove_empty_rows": true
            }
          },
          "t_orders": {
            "settings": {
              "remove_empty_rows": true
            }
          }
        }
      },
      "rows": {
        "t_customers": 2,
        "t_orders": 3
      }
    },
    {
      "name": "remove duplicate records leaves out a repeated row, and links to it point at the row that is kept",
      "config": {
        "tables": {
          "t_customers": {
            "settings": {
              "remove_duplicate_records": true
            }
          },
          "t_orders": {
            "settings": {
              "remove_duplicate_records": true
            }
          }
        }
      },
      "rows": {
        "t_customers": 2,
        "t_orders": 4
      },
      "cells": {
        "t_orders.r5.f_customer": [
          "r1"
        ]
      }
    },
    {
      "name": "trim extra spaces makes a row a repeat of another",
      "config": {
        "tables": {
          "t_orders": {
            "settings": {
              "trim_extra_spaces": true,
              "remove_duplicate_records": true
            }
          }
        }
      },
      "rows": {
        "t_orders": 3
      },
      "cells": {
        "t_orders.r2.f_title": "A-1"
      }
    },
    {
      "name": "all three together",
      "config": {
        "tables": {
          "t_customers": {
            "settings": {
              "remove_duplicate_records": true,
              "trim_extra_spaces": true,
              "remove_empty_rows": true
            }
          },
          "t_orders": {
            "settings": {
              "remove_duplicate_records": true,
              "trim_extra_spaces": true,
              "remove_empty_rows": true
            }
          }
        }
      },
      "rows": {
        "t_customers": 1,
        "t_orders": 2
      },
      "cells": {
        "t_orders.r5.f_customer": [
          "r1"
        ]
      }
    },
    {
      "name": "the switches look at the fields that are imported only",
      "config": {
        "tables": {
          "t_orders": {
            "fields": {
              "f_title": {
                "include": false
              },
              "f_total": {
                "include": false
              }
            },
            "settings": {
              "remove_duplicate_records": true
            }
          }
        }
      },
      "rows": {
        "t_orders": 3
      }
    }
  ]
}
`

const sbaseFieldTypesJSON = `{
  "cases": [
    { "name": "text to number", "from": "text", "to": "number", "value": "12", "want": 12 },
    { "name": "text to number with a thousands comma", "from": "text", "to": "number", "value": "1,200", "want": 1200 },
    { "name": "text that is not a number", "from": "text", "to": "number", "value": "abc", "error": "cannot be read as Number" },
    { "name": "a decimal into a whole number", "from": "text", "to": "number", "value": "1.5", "error": "cannot be read as Number" },
    { "name": "text to decimal", "from": "text", "to": "decimal", "value": "1.5", "want": 1.5 },
    { "name": "an empty text is an empty cell", "from": "text", "to": "number", "value": "", "want": null },
    { "name": "text to checkbox: yes", "from": "text", "to": "boolean", "value": "Yes", "want": true },
    { "name": "text to checkbox: 0", "from": "text", "to": "boolean", "value": "0", "want": false },
    { "name": "text to checkbox: maybe", "from": "text", "to": "boolean", "value": "maybe", "error": "cannot be read as Checkbox" },
    { "name": "text to year", "from": "text", "to": "year", "value": "2024", "want": 2024 },
    { "name": "text to year out of range", "from": "text", "to": "year", "value": "12345", "error": "is not a year" },
    { "name": "text to rating", "from": "text", "to": "rating", "value": "4", "want": 4 },
    { "name": "text to rating out of range", "from": "text", "to": "rating", "value": "6", "error": "is not a rating" },
    { "name": "text to email", "from": "text", "to": "email", "value": "a@b.co", "want": "a@b.co" },
    { "name": "text that is not an email", "from": "text", "to": "email", "value": "nope", "error": "is not a valid Email" },
    { "name": "text that is not a url", "from": "text", "to": "url", "value": "not a url", "error": "is not a valid URL" },
    { "name": "text to json", "from": "text", "to": "json", "value": "{\"a\":1}", "want": { "a": 1 } },
    { "name": "text that is not json", "from": "text", "to": "json", "value": "x", "error": "is not valid JSON" },
    { "name": "number to text", "from": "number", "to": "text", "value": 10, "want": "10" },
    { "name": "number to checkbox", "from": "number", "to": "boolean", "value": 1, "want": true },
    { "name": "number that is not 0 or 1 to checkbox", "from": "number", "to": "boolean", "value": 2, "error": "cannot be read as Checkbox" },
    { "name": "number to percent", "from": "number", "to": "percent", "value": 5, "want": 5 },
    { "name": "checkbox to text", "from": "boolean", "to": "longText", "value": true, "want": "true" },
    { "name": "checkbox to number", "from": "boolean", "to": "number", "value": true, "want": 1 },
    { "name": "text to date", "from": "text", "to": "date", "value": "2026-12-31", "want": "2026-12-31" },
    { "name": "text to date, day first", "from": "text", "to": "date", "value": "02/01/2026", "want": "2026-01-02" },
    { "name": "text to date with slashes", "from": "text", "to": "date", "value": "2026/01/02", "want": "2026-01-02" },
    { "name": "date from a date and time", "from": "text", "to": "date", "value": "2026-12-31 18:30", "want": "2026-12-31" },
    { "name": "text to date that is not a day", "from": "text", "to": "date", "value": "2026-02-30", "error": "cannot be read as Date" },
    { "name": "text that is not a date", "from": "text", "to": "date", "value": "tomorrow", "error": "cannot be read as Date" },
    { "name": "a number is not a date", "from": "number", "to": "date", "value": 20261231, "error": "cannot be read as Date" },
    { "name": "an empty text is an empty date", "from": "text", "to": "date", "value": "", "want": null },
    { "name": "text to datetime", "from": "text", "to": "datetime", "value": "2026-12-31 18:30", "want": "2026-12-31T18:30:00Z" },
    { "name": "datetime with a zone is written in UTC", "from": "text", "to": "datetime", "value": "2026-12-31T18:30:00+05:30", "want": "2026-12-31T13:00:00Z" },
    { "name": "a date alone is midnight", "from": "text", "to": "datetime", "value": "2026-12-31", "want": "2026-12-31T00:00:00Z" },
    { "name": "text that is not a datetime", "from": "text", "to": "datetime", "value": "2026-12-31 25:00", "error": "cannot be read as Date time" },
    { "name": "text to time", "from": "text", "to": "time", "value": "18:30", "want": "18:30:00" },
    { "name": "text to time with seconds", "from": "text", "to": "time", "value": "08:05:09", "want": "08:05:09" },
    { "name": "text to time with PM", "from": "text", "to": "time", "value": "6:30 PM", "want": "18:30:00" },
    { "name": "text to time out of range", "from": "text", "to": "time", "value": "25:00", "error": "cannot be read as Time" }
  ]
}
`
