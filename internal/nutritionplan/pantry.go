package nutritionplan

// The pantry is every food a prep draft may hold. A model that writes a draft
// chooses from it by id and from nothing else, so every food in a draft is a
// USDA FoodData Central record this service carries the facts for.
//
// Today the pantry is the template's own list. A food is added to pantryOnly
// only after its facts, portions, and FDC id have been checked against
// FoodData Central (spec 051, research D10); nothing here is estimated.

// pantryOnly holds foods a draft may use that the calculator's template does
// not pick from. It is empty until the checked additions land.
var pantryOnly = []Food{}

// Pantry returns the foods a prep draft may use, the template's list first.
func Pantry() []Food {
	out := make([]Food, 0, len(Foods)+len(pantryOnly))
	out = append(out, Foods...)
	return append(out, pantryOnly...)
}

// PantryFood returns the pantry food with the given id. An empty id is never
// found.
func PantryFood(id string) (Food, bool) {
	if f, ok := FoodByID(id); ok {
		return f, true
	}
	if id == "" {
		return Food{}, false
	}
	for _, f := range pantryOnly {
		if f.ID == id {
			return f, true
		}
	}
	return Food{}, false
}

// Allowed reports whether the food carries none of the excluded tags.
func (f Food) Allowed(excluded []string) bool { return f.allowed(excluded) }
